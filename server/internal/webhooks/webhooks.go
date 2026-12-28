// SPDX-License-Identifier: AGPL-3.0-or-later

// Package webhooks sends events to other systems. docs/WEBHOOKS.md describes what they get and
// how they check that it comes from here.
package webhooks

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"net/url"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/access"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/audit"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/clock"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/db"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/users"
)

// These errors and users.InvalidError are the caller's doing. Every other error is a fault.
var (
	ErrNotFound          = errors.New("no such webhook in this organization")
	ErrAddressNotAllowed = errors.New("the address leads to a private network, which the server's settings do not allow")
	ErrAddressNotFound   = errors.New("the server cannot find this address; check its name")
)

const (
	maxURL      = 2000
	secretBytes = 32
)

// Webhook is an address that gets events.
type Webhook struct {
	ID         uuid.UUID
	URL        string
	EventTypes []string // sorted, without repeats
	CreatedAt  time.Time
}

// Changes holds the details to change. Nil means no change.
type Changes struct {
	URL        *string
	EventTypes *[]api.EventType
}

// Delivery is an event that a webhook gets.
type Delivery struct {
	ID, EventID uuid.UUID
	EventType   string
	EventAt     time.Time
	Status      string
	Attempts    []Attempt
}

// Attempt is one try to send it.
type Attempt struct {
	Number         int32
	At             time.Time
	ResponseStatus *int32 // nil without an answer
	Error          *string
}

// Store reads and changes webhooks.
type Store struct {
	Pool    *pgxpool.Pool
	Clock   clock.Clock
	Network Network
}

// List returns up to limit webhooks of an org whose ID comes after the given one.
func (s Store) List(ctx context.Context, orgID, after uuid.UUID, limit int32) ([]Webhook, error) {
	rows, err := db.New(s.Pool).ListWebhooks(ctx, db.ListWebhooksParams{OrgID: orgID, AfterID: after, MaxRows: limit})
	found := make([]Webhook, len(rows))
	for i, row := range rows {
		found[i] = webhook(db.GetWebhookRow(row))
	}
	return found, err
}

// Create adds a webhook to the actor's org. It also returns the secret for checking
// signatures, which nothing returns later.
func (s Store) Create(ctx context.Context, actor access.Actor, address string, types []api.EventType) (Webhook, string, error) {
	id, err := uuid.NewV7()
	if err != nil {
		return Webhook{}, "", err
	}
	w := Webhook{ID: id, CreatedAt: s.Clock.Now().Truncate(time.Microsecond)}
	if w, err = s.with(ctx, w, Changes{&address, &types}); err != nil {
		return Webhook{}, "", err
	}
	secret := make([]byte, secretBytes)
	_, _ = rand.Read(secret) // which never fails
	err = pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		err := db.New(tx).InsertWebhook(ctx, db.InsertWebhookParams{
			ID: id, OrgID: actor.OrgID, Url: w.URL, EventTypes: w.EventTypes, Secret: secret, CreatedAt: w.CreatedAt,
		})
		if err != nil {
			return err
		}
		return s.log(ctx, tx, actor, "created", id, nil, w.audited())
	})
	return w, secretPrefix + base64.StdEncoding.EncodeToString(secret), err
}

// Update changes a webhook in the actor's org and returns the result.
func (s Store) Update(ctx context.Context, actor access.Actor, id uuid.UUID, c Changes) (Webhook, error) {
	// Before the lock, because looking up the name can take a while.
	changed, err := s.with(ctx, Webhook{}, c)
	if err != nil {
		return Webhook{}, err
	}
	var after Webhook
	err = s.change(ctx, actor, id, func(tx pgx.Tx, q *db.Queries, before Webhook) error {
		after = before
		if c.URL != nil {
			after.URL = changed.URL
		}
		if c.EventTypes != nil {
			after.EventTypes = changed.EventTypes
		}
		if after.URL == before.URL && slices.Equal(after.EventTypes, before.EventTypes) {
			return nil
		}
		err := q.UpdateWebhook(ctx, db.UpdateWebhookParams{Url: after.URL, EventTypes: after.EventTypes, OrgID: actor.OrgID, ID: id})
		if err != nil {
			return err
		}
		return s.log(ctx, tx, actor, "updated", id, before.audited(), after.audited())
	})
	return after, err
}

// Delete removes a webhook from the actor's org, with its deliveries.
func (s Store) Delete(ctx context.Context, actor access.Actor, id uuid.UUID) error {
	return s.change(ctx, actor, id, func(tx pgx.Tx, q *db.Queries, before Webhook) error {
		if err := q.DeleteWebhook(ctx, db.DeleteWebhookParams{OrgID: actor.OrgID, ID: id}); err != nil {
			return err
		}
		return s.log(ctx, tx, actor, "deleted", id, before.audited(), nil)
	})
}

// Deliveries returns up to limit deliveries of a webhook, the latest first. They come before
// the given one, unless that is nil.
func (s Store) Deliveries(ctx context.Context, orgID, id uuid.UUID, before *uuid.UUID, limit int32) ([]Delivery, error) {
	q := db.New(s.Pool)
	if _, err := get(ctx, q, orgID, id); err != nil {
		return nil, err
	}
	rows, err := q.ListWebhookDeliveries(ctx, db.ListWebhookDeliveriesParams{OrgID: orgID, WebhookID: id, BeforeID: before, MaxRows: limit})
	if err != nil {
		return nil, err
	}
	found, ids, place := make([]Delivery, len(rows)), make([]uuid.UUID, len(rows)), map[uuid.UUID]int{}
	for i, row := range rows {
		found[i] = Delivery{ID: row.ID, EventID: row.EventID, EventType: row.Type, EventAt: row.At, Status: row.Status}
		ids[i], place[row.ID] = row.ID, i
	}
	attempts, err := q.ListWebhookAttempts(ctx, db.ListWebhookAttemptsParams{OrgID: orgID, DeliveryIds: ids})
	for _, a := range attempts {
		d := &found[place[a.DeliveryID]]
		d.Attempts = append(d.Attempts, Attempt{a.Number, a.At, a.ResponseStatus, a.Error})
	}
	return found, err
}

// with returns the webhook after valid changes.
func (s Store) with(ctx context.Context, w Webhook, c Changes) (Webhook, error) {
	if c.EventTypes != nil {
		if len(*c.EventTypes) == 0 {
			return Webhook{}, users.InvalidError("a webhook needs at least one type of event")
		}
		var err error
		if w.EventTypes, err = users.CleanSet("type of event", *c.EventTypes); err != nil {
			return Webhook{}, err
		}
	}
	if c.URL != nil {
		if err := s.Network.check(ctx, *c.URL); err != nil {
			return Webhook{}, err
		}
		w.URL = *c.URL
	}
	return w, nil
}

// change runs a change to a webhook in the actor's org. These happen one at a time.
func (s Store) change(ctx context.Context, actor access.Actor, id uuid.UUID, do func(pgx.Tx, *db.Queries, Webhook) error) error {
	return pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		q := db.New(tx)
		if err := q.LockOrg(ctx, actor.OrgID); err != nil {
			return err
		}
		before, err := get(ctx, q, actor.OrgID, id)
		if err != nil {
			return err
		}
		return do(tx, q, before)
	})
}

func get(ctx context.Context, q *db.Queries, orgID, id uuid.UUID) (Webhook, error) {
	row, err := q.GetWebhook(ctx, db.GetWebhookParams{OrgID: orgID, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return Webhook{}, ErrNotFound
	}
	return webhook(row), err
}

func webhook(row db.GetWebhookRow) Webhook {
	return Webhook{ID: row.ID, URL: row.Url, EventTypes: row.EventTypes, CreatedAt: row.CreatedAt}
}

func (s Store) log(ctx context.Context, tx pgx.Tx, actor access.Actor, verb string, id uuid.UUID, before, after any) error {
	return audit.Write(ctx, tx, audit.Entry{
		OrgID: actor.OrgID, Actor: audit.User(actor.UserID), Action: "webhook." + verb,
		Target: audit.Target{Kind: "webhook", ID: id}, At: s.Clock.Now(), Before: before, After: after,
	})
}

// audited returns what the audit log keeps of a webhook. The rest of the address can hold a
// secret, as in those of many chat programs.
func (w Webhook) audited() any {
	host := ""
	if u, err := url.Parse(w.URL); err == nil {
		host = u.Scheme + "://" + u.Host
	}
	return struct {
		Host       string   `json:"host"`
		EventTypes []string `json:"event_types"`
	}{host, w.EventTypes}
}
