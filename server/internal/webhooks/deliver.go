// SPDX-License-Identifier: AGPL-3.0-or-later

package webhooks

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/clock"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/db"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/events"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/jobs"
)

// The signature follows the Standard Webhooks specification, for which many languages have a
// library.
const (
	secretPrefix    = "whsec_"
	signaturePrefix = "v1,"
)

// Args are the arguments of the job that sends one event to one webhook.
type Args struct {
	OrgID      uuid.UUID `json:"org_id"`
	DeliveryID uuid.UUID `json:"delivery_id"`
}

// Kind names the job in the queue.
func (Args) Kind() string { return "send_webhook" }

// InsertOpts puts webhooks in a queue of their own, so that slow receivers hold up nothing else.
func (Args) InsertOpts() river.InsertOpts {
	return river.InsertOpts{Queue: jobs.WebhookQueue, MaxAttempts: events.Tries}
}

// Queue adds a delivery for each webhook of the org that wants the event, in the transaction
// that marks the event as dispatched.
func Queue(ctx context.Context, tx pgx.Tx, orgID, eventID uuid.UUID, eventType string) error {
	q := db.New(tx)
	ids, err := q.ListWebhooksFor(ctx, db.ListWebhooksForParams{OrgID: orgID, Type: eventType})
	if err != nil {
		return err
	}
	for _, webhookID := range ids {
		id, err := uuid.NewV7()
		if err != nil {
			return err
		}
		if err := q.InsertWebhookDelivery(ctx, db.InsertWebhookDeliveryParams{ID: id, OrgID: orgID, WebhookID: webhookID, EventID: eventID}); err != nil {
			return err
		}
		if err := events.Enqueue(ctx, tx, Args{OrgID: orgID, DeliveryID: id}); err != nil {
			return err
		}
	}
	return nil
}

// Worker sends events to webhooks. A receiver can get an event twice, if the server stops or
// loses its answer, but each time with the same ID.
type Worker struct {
	river.WorkerDefaults[Args]
	Pool    *pgxpool.Pool
	Clock   clock.Clock
	Network Network
}

// NextRetry waits longer after each try.
func (w Worker) NextRetry(job *river.Job[Args]) time.Time {
	return events.NextTry(w.Clock, job.Attempt)
}

// Work makes one try and adds it to the delivery log.
func (w Worker) Work(ctx context.Context, job *river.Job[Args]) error {
	orgID, id := job.Args.OrgID, job.Args.DeliveryID
	d, err := db.New(w.Pool).GetWebhookDelivery(ctx, db.GetWebhookDeliveryParams{OrgID: orgID, ID: id})
	if errors.Is(err, pgx.ErrNoRows) { // the webhook was deleted
		return nil
	} else if err != nil {
		return err
	}
	if d.Status != string(api.WebhookDeliveryStatusPending) {
		return nil
	}

	at := w.Clock.Now()
	status, failure := w.send(ctx, d, at)
	if err := ctx.Err(); err != nil { // the server stops, which says nothing about the receiver
		return err
	}
	result := api.WebhookDeliveryStatusPending
	switch {
	case failure == nil:
		result = api.WebhookDeliveryStatusDelivered
	case job.Attempt >= job.MaxAttempts:
		result = api.WebhookDeliveryStatusFailed
	}
	err = pgx.BeginFunc(ctx, w.Pool, func(tx pgx.Tx) error {
		q := db.New(tx)
		added, err := q.InsertWebhookAttempt(ctx, db.InsertWebhookAttemptParams{
			OrgID: orgID, DeliveryID: id, At: at, ResponseStatus: status, Error: (*string)(failure),
		})
		if err != nil || added == 0 {
			return err
		}
		return q.SetWebhookDeliveryStatus(ctx, db.SetWebhookDeliveryStatusParams{Status: string(result), OrgID: orgID, ID: id})
	})
	if err == nil && failure != nil {
		err = fmt.Errorf("the webhook delivery %s failed: %s", id, *failure)
	}
	return err
}

// send returns the status of the answer, if there was one, and why the try failed, if it did.
func (w Worker) send(ctx context.Context, d db.GetWebhookDeliveryRow, at time.Time) (*int32, *api.WebhookError) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, d.Url, bytes.NewReader(d.Payload))
	if err != nil {
		return nil, new(api.WebhookErrorConnectionFailed)
	}
	timestamp := strconv.FormatInt(at.Unix(), 10)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "Kilroy-Fleet")
	req.Header.Set("Webhook-Id", d.EventID.String())
	req.Header.Set("Webhook-Timestamp", timestamp)
	req.Header.Set("Webhook-Signature", sign(d.Secret, d.EventID.String(), timestamp, d.Payload))
	res, err := w.Network.Client(strings.EqualFold(req.URL.Scheme, "https")).Do(req)
	if err != nil {
		return nil, new(explain(err))
	}
	_ = res.Body.Close()            // nobody reads what it says
	status := int32(res.StatusCode) //nolint:gosec // three digits
	if status < 200 || status > 299 {
		return &status, new(api.WebhookErrorBadStatus)
	}
	return &status, nil
}

func sign(secret []byte, id, timestamp string, payload []byte) string {
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(id + "." + timestamp + "."))
	mac.Write(payload)
	return signaturePrefix + base64.StdEncoding.EncodeToString(mac.Sum(nil))
}
