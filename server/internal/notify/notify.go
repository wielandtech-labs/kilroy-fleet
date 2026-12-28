// SPDX-License-Identifier: AGPL-3.0-or-later

// Package notify works out who gets an event, and sends the emails.
package notify

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/mail"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/clock"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/db"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/events"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/webhooks"
)

// roles says who can get each kind of email: whoever may see in the dashboard what it is about.
var roles = map[api.AlertKind][]string{
	api.AlertKindSafetyDefect:     {string(api.RoleAdmin), string(api.RoleManager), string(api.RoleMechanic)},
	api.AlertKindHold:             {string(api.RoleAdmin), string(api.RoleManager), string(api.RoleMechanic)},
	api.AlertKindMissedInspection: {string(api.RoleAdmin), string(api.RoleManager)},
}

// Dispatcher adds an email for each person and a delivery for each webhook that wants an event.
type Dispatcher struct {
	river.WorkerDefaults[events.DispatchArgs]
	Pool  *pgxpool.Pool
	Clock clock.Clock
	// Email is false without a mail server. Nobody gets old emails once there is one.
	Email bool
}

// Work dispatches an event. If the server stops in between, nothing is saved and the next try
// starts over. Once it is done, more tries do nothing.
func (d Dispatcher) Work(ctx context.Context, job *river.Job[events.DispatchArgs]) error {
	orgID, id := job.Args.OrgID, job.Args.EventID
	return pgx.BeginFunc(ctx, d.Pool, func(tx pgx.Tx) error {
		q := db.New(tx)
		event, err := q.EventToDispatch(ctx, db.EventToDispatchParams{OrgID: orgID, ID: id})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		} else if err != nil {
			return err
		}
		now := d.Clock.Now()
		if event.Alert != nil && d.Email {
			users, err := q.InsertEmailDeliveries(ctx, db.InsertEmailDeliveriesParams{
				OrgID: orgID, EventID: id, SiteID: event.SiteID, Alert: *event.Alert, Roles: roles[api.AlertKind(*event.Alert)], Now: now,
			})
			if err != nil {
				return err
			}
			for _, userID := range users {
				if err := events.Enqueue(ctx, tx, EmailArgs{OrgID: orgID, EventID: id, UserID: userID}); err != nil {
					return err
				}
			}
		}
		if err := webhooks.Queue(ctx, tx, orgID, id, event.Type); err != nil {
			return err
		}
		return q.MarkEventDispatched(ctx, db.MarkEventDispatchedParams{At: &now, OrgID: orgID, ID: id})
	})
}

// EmailArgs are the arguments of the job that sends one email.
type EmailArgs struct {
	OrgID   uuid.UUID `json:"org_id"`
	EventID uuid.UUID `json:"event_id"`
	UserID  uuid.UUID `json:"user_id"`
}

// Kind names the job in the queue.
func (EmailArgs) Kind() string { return "send_email" }

// InsertOpts limits the tries.
func (EmailArgs) InsertOpts() river.InsertOpts { return river.InsertOpts{MaxAttempts: events.Tries} }

// The states of an email. The migration that adds them says what they mean.
const (
	pending   = "pending"
	sending   = "sending"
	sent      = "sent"
	failed    = "failed"
	unknown   = "unknown"
	cancelled = "cancelled"
)

// EmailWorker sends emails.
type EmailWorker struct {
	river.WorkerDefaults[EmailArgs]
	Pool      *pgxpool.Pool
	Clock     clock.Clock
	Logger    *slog.Logger
	Mailer    *Mailer // nil without a mail server
	PublicURL string
}

// Timeout is longer than one try, so that nothing else takes the job over during it.
func (EmailWorker) Timeout(*river.Job[EmailArgs]) time.Duration {
	return prepareTimeout + answerTimeout + 15*time.Second
}

// NextRetry waits longer after each try.
func (w EmailWorker) NextRetry(job *river.Job[EmailArgs]) time.Time {
	return events.NextTry(w.Clock, job.Attempt)
}

// errTaken means that something else moved the email on in the meantime.
var errTaken = errors.New("the email is no longer waiting")

// Work sends an email unless it was sent before. It never sends one again that may have gone
// out already.
func (w EmailWorker) Work(ctx context.Context, job *river.Job[EmailArgs]) error {
	args := job.Args
	row, err := db.New(w.Pool).GetEmailDelivery(ctx, db.GetEmailDeliveryParams{OrgID: args.OrgID, EventID: args.EventID, UserID: args.UserID})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	} else if err != nil {
		return err
	}
	switch {
	case row.Status == sending: // the server stopped before it saved the answer
		return w.giveUp(ctx, args, errUncertain)
	case row.Status != pending:
		return nil
	case !row.Active || w.Mailer == nil || row.Alert == nil:
		return w.move(ctx, args, pending, cancelled)
	}

	subject, body, err := compose(api.AlertKind(*row.Alert), row.Payload, w.PublicURL)
	if err != nil {
		return err
	}
	message, err := email{
		id: args.EventID.String() + "." + args.UserID.String(), from: w.Mailer.From, to: mail.Address{Name: row.Name, Address: row.Email},
		subject: subject, body: body, at: w.Clock.Now(),
	}.encode(w.PublicURL)
	if err != nil {
		return err
	}
	from := pending
	err = w.Mailer.send(ctx, row.Email, message, func() error {
		err := w.move(ctx, args, pending, sending)
		if err == nil {
			from = sending
		}
		return err
	})
	// The result counts even if the server is about to stop.
	ctx = context.WithoutCancel(ctx)
	switch {
	case err == nil:
		return w.move(ctx, args, sending, sent)
	case errors.Is(err, errTaken):
		return nil
	case errors.Is(err, errUncertain):
		return w.giveUp(ctx, args, err)
	case job.Attempt >= job.MaxAttempts:
		return errors.Join(err, w.move(ctx, args, from, failed))
	case from == sending:
		return errors.Join(err, w.move(ctx, args, sending, pending))
	}
	return err
}

func (w EmailWorker) giveUp(ctx context.Context, args EmailArgs, why error) error {
	w.Logger.ErrorContext(ctx, "an email may not have been sent, and is not sent again so that nobody gets it twice",
		"event_id", args.EventID, "user_id", args.UserID, "error", why)
	return w.move(ctx, args, sending, unknown)
}

func (w EmailWorker) move(ctx context.Context, args EmailArgs, from, to string) error {
	moved, err := db.New(w.Pool).MoveEmailDelivery(ctx, db.MoveEmailDeliveryParams{
		ToStatus: to, Now: w.Clock.Now(), OrgID: args.OrgID, EventID: args.EventID, UserID: args.UserID, FromStatus: from,
	})
	if err != nil {
		return fmt.Errorf("save the state of an email: %w", err)
	}
	if moved == 0 {
		return errTaken
	}
	return nil
}

// keep is how long events and the log of their deliveries stay.
const keep = 30 * 24 * time.Hour

// CleanArgs are the arguments of the job that removes old events, which has none.
type CleanArgs struct{}

// Kind names the job in the queue.
func (CleanArgs) Kind() string { return "remove_old_events" }

// InsertOpts turns retries off, because the next run does the same work.
func (CleanArgs) InsertOpts() river.InsertOpts { return river.InsertOpts{MaxAttempts: 1} }

// Cleaner removes old events. The records that they were about stay.
type Cleaner struct {
	river.WorkerDefaults[CleanArgs]
	Pool   *pgxpool.Pool
	Clock  clock.Clock
	Logger *slog.Logger
}

// Work removes the old events of every org.
func (c Cleaner) Work(ctx context.Context, _ *river.Job[CleanArgs]) error {
	count, err := db.New(c.Pool).DeleteEventsBefore(ctx, c.Clock.Now().Add(-keep))
	if count > 0 {
		c.Logger.InfoContext(ctx, "removed old events", "count", count)
	}
	return err
}
