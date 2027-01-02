// SPDX-License-Identifier: AGPL-3.0-or-later

// Package devices keeps what phones and browsers say about their own trouble: the signed reports
// that a phone could not send yet, and crashes.
package devices

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/access"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/audit"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/clock"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/db"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/users"
)

const (
	// lateAfter is how long a phone can hold a signed report before someone should look.
	lateAfter = 24 * time.Hour
	maxHeld   = 200
	// keep is how long crash reports stay, and phones that hold nothing and say nothing. A sign-in
	// on a phone ends after as long without use.
	keep = 90 * 24 * time.Hour
)

var (
	// ErrPhoneNotFound means that the org has no such phone.
	ErrPhoneNotFound = errors.New("there is no such phone")
	// ErrTooManyCrashes means that a user sent so many reports that more would not help.
	ErrTooManyCrashes = errors.New("there are too many crash reports from this user")
	// ErrUnknownCursor means that a list cannot go on from there.
	ErrUnknownCursor = errors.New("there is no such crash report")
)

// Store reads and saves what devices say.
type Store struct {
	Pool  *pgxpool.Pool
	Clock clock.Clock
}

// Phone is a phone with the driver app, as it last described itself.
type Phone struct {
	ID                         uuid.UUID
	Name, AppVersion, Platform string
	ReportedBy                 uuid.UUID
	ReportedAt                 time.Time
	Held                       []Held
}

// Held is a signed inspection or review that the server does not have completely.
type Held struct {
	ID             uuid.UUID
	Kind           api.UnsentKind
	DriverID       uuid.UUID
	UnitNumber     string
	SignedAt       time.Time
	Refusal        *string
	NeedsAttention bool
}

// corrected turns a time of a device's clock into the server's, and never into one ahead of now.
func corrected(t, deviceNow, now time.Time) time.Time {
	t = t.Add(now.Sub(deviceNow))
	if t.After(now) {
		return now
	}
	return t
}

// SaveReport replaces what a phone said before.
func (s Store) SaveReport(ctx context.Context, actor access.Actor, id uuid.UUID, r api.PhoneReport) error {
	now := s.Clock.Now()
	phone := db.SavePhoneParams{ID: id, OrgID: actor.OrgID, ReportedBy: actor.UserID, ReportedAt: now}
	var err error
	if phone.Name, err = users.CleanName("name", r.Name); err != nil {
		return err
	}
	if phone.AppVersion, err = users.CleanName("app_version", r.AppVersion); err != nil {
		return err
	}
	if phone.Platform, err = users.CleanName("platform", r.Platform); err != nil {
		return err
	}
	if len(r.Unsent) > maxHeld {
		return users.InvalidError(fmt.Sprintf("unsent can have at most %d entries", maxHeld))
	}
	rows := make([]db.InsertPhoneUnsentParams, len(r.Unsent))
	for i, u := range r.Unsent {
		if !u.Kind.Valid() {
			return users.InvalidError("there is no kind of report with this name")
		}
		unit, err := users.CleanName("unit_number", u.UnitNumber)
		if err != nil {
			return err
		}
		if u.Refusal != nil {
			if _, err := users.CleanName("refusal", *u.Refusal); err != nil {
				return err
			}
		}
		rows[i] = db.InsertPhoneUnsentParams{
			OrgID: actor.OrgID, PhoneID: id, ReportID: u.Id, Kind: string(u.Kind), DriverID: u.DriverId, UnitNumber: unit,
			SignedAt: corrected(u.SignedAt, r.PhoneTimeAtSync, now), PhotoIds: append([]uuid.UUID{}, u.PhotoIds...), Refusal: u.Refusal,
		}
	}
	return pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		q := db.New(tx)
		// This locks the phone, so that two reports at once do not mix.
		if err := q.SavePhone(ctx, phone); err != nil {
			return err
		}
		if err := q.DeletePhoneUnsent(ctx, db.DeletePhoneUnsentParams{OrgID: actor.OrgID, PhoneID: id}); err != nil {
			return err
		}
		var failed error
		q.InsertPhoneUnsent(ctx, rows).Exec(func(_ int, err error) { failed = errors.Join(failed, err) })
		return failed
	})
}

// Phones returns up to limit phones of an org, whose ID comes after the given one.
func (s Store) Phones(ctx context.Context, orgID, after uuid.UUID, limit int32) ([]Phone, error) {
	q := db.New(s.Pool)
	rows, err := q.ListAppPhones(ctx, db.ListAppPhonesParams{OrgID: orgID, AfterID: after, MaxRows: limit})
	if err != nil {
		return nil, err
	}
	found, ids, index := make([]Phone, len(rows)), make([]uuid.UUID, len(rows)), map[uuid.UUID]int{}
	for i, row := range rows {
		found[i] = Phone{
			ID: row.ID, Name: row.Name, AppVersion: row.AppVersion, Platform: row.Platform, ReportedBy: row.ReportedBy, ReportedAt: row.ReportedAt,
		}
		ids[i], index[row.ID] = row.ID, i
	}
	held, err := q.ListHeldReports(ctx, db.ListHeldReportsParams{OrgID: orgID, PhoneIds: ids})
	if err != nil {
		return nil, err
	}
	late := s.Clock.Now().Add(-lateAfter)
	for _, h := range held {
		phone := &found[index[h.PhoneID]]
		phone.Held = append(phone.Held, Held{
			ID: h.ReportID, Kind: api.UnsentKind(h.Kind), DriverID: h.DriverID, UnitNumber: h.UnitNumber, SignedAt: h.SignedAt, Refusal: h.Refusal,
			NeedsAttention: h.Refusal != nil || h.SignedAt.Before(late), // as in CountPhonesNeedingAttention
		})
	}
	return found, nil
}

// CountNeedingAttention returns how many phones of an org hold a report that needs attention.
func CountNeedingAttention(ctx context.Context, q *db.Queries, orgID uuid.UUID, now time.Time) (int64, error) {
	return q.CountPhonesNeedingAttention(ctx, db.CountPhonesNeedingAttentionParams{OrgID: orgID, SignedBefore: now.Add(-lateAfter)})
}

type auditedReport struct {
	ID         uuid.UUID `json:"id"`
	DriverID   uuid.UUID `json:"driver_id"`
	UnitNumber string    `json:"unit_number"`
	SignedAt   time.Time `json:"signed_at"`
}

// Forget takes a phone off the list. What it held may be lost, so the audit log keeps that.
func (s Store) Forget(ctx context.Context, actor access.Actor, id uuid.UUID) error {
	return pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		q := db.New(tx)
		name, err := q.LockAppPhone(ctx, db.LockAppPhoneParams{OrgID: actor.OrgID, ID: id})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrPhoneNotFound
		} else if err != nil {
			return err
		}
		held, err := q.ListHeldReports(ctx, db.ListHeldReportsParams{OrgID: actor.OrgID, PhoneIds: []uuid.UUID{id}})
		if err != nil {
			return err
		}
		reports := make([]auditedReport, len(held))
		for i, h := range held {
			reports[i] = auditedReport{h.ReportID, h.DriverID, h.UnitNumber, h.SignedAt.UTC()}
		}
		if err := q.DeleteAppPhone(ctx, db.DeleteAppPhoneParams{OrgID: actor.OrgID, ID: id}); err != nil {
			return err
		}
		return audit.Write(ctx, tx, audit.Entry{
			OrgID: actor.OrgID, Actor: audit.User(actor.UserID), Action: "phone.forgotten",
			Target: audit.Target{Kind: "phone", ID: id}, At: s.Clock.Now(), Before: struct {
				Name string          `json:"name"`
				Held []auditedReport `json:"held_reports"`
			}{name, reports},
		})
	})
}

// CleanArgs asks for the daily cleanup.
type CleanArgs struct{}

// Kind names the job in the database, so it must not change.
func (CleanArgs) Kind() string { return "remove_old_device_reports" }

// InsertOpts turns retries off, because the next run does the same work.
func (CleanArgs) InsertOpts() river.InsertOpts { return river.InsertOpts{MaxAttempts: 1} }

// Cleaner removes old crash reports, and phones that hold nothing and have been silent for long.
type Cleaner struct {
	river.WorkerDefaults[CleanArgs]
	Store  Store
	Logger *slog.Logger
}

// Work cleans up in every org.
func (c Cleaner) Work(ctx context.Context, _ *river.Job[CleanArgs]) error {
	q, before := db.New(c.Store.Pool), c.Store.Clock.Now().Add(-keep)
	crashes, err := q.DeleteCrashReportsBefore(ctx, before)
	if err != nil {
		return err
	}
	phones, err := q.DeleteSilentPhones(ctx, before)
	if crashes+phones > 0 {
		c.Logger.InfoContext(ctx, "removed old reports of devices", "crashes", crashes, "phones", phones)
	}
	return err
}
