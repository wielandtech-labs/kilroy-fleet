// SPDX-License-Identifier: AGPL-3.0-or-later

// Package events records what happened, so that emails and webhooks can tell people and other
// systems about it. An event is saved together with the change that it is about, or not at all.
package events

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/clock"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/db"
)

// Payload is what a webhook gets. docs/WEBHOOKS.md describes it, and receivers depend on it, so
// only add to it.
type Payload struct {
	ID    uuid.UUID     `json:"id"`
	Type  api.EventType `json:"type"`
	At    time.Time     `json:"at"`
	Actor *Person       `json:"actor"` // nil if the server did it
	Site  Site          `json:"site"`
	// Vehicle is nil for an event about several.
	Vehicle *Vehicle `json:"vehicle"`

	// The one that fits the type is set.
	Defect        *Defect           `json:"defect,omitempty"`
	Change        *api.DefectEvent  `json:"change,omitempty"`
	Certification *Certification    `json:"certification,omitempty"`
	Inspection    *Inspection       `json:"inspection,omitempty"`
	Amendment     *Amendment        `json:"amendment,omitempty"`
	Hold          *Hold             `json:"hold,omitempty"`
	Missed        *MissedInspection `json:"missed,omitempty"`
}

// Person is a user.
type Person struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

// Site is where the vehicle belonged when the event happened.
type Site struct {
	ID       uuid.UUID `json:"id"`
	Name     string    `json:"name"`
	TimeZone string    `json:"time_zone"`
}

// Vehicle is the vehicle that the event is about.
type Vehicle struct {
	ID         uuid.UUID `json:"id"`
	UnitNumber string    `json:"unit_number"`
}

// Defect is a defect after the event.
type Defect struct {
	ID            uuid.UUID          `json:"id"`
	Status        api.DefectStatus   `json:"status"`
	Severity      api.DefectSeverity `json:"severity"`
	Revision      int32              `json:"revision"`
	AssigneeID    *uuid.UUID         `json:"assignee_id"`
	ReportedAt    time.Time          `json:"reported_at"`
	Note          string             `json:"note"` // of the first report
	ZoneName      *string            `json:"zone_name"`
	ComponentName *string            `json:"component_name"`
}

// Certification is what someone signed about a defect.
type Certification struct {
	ID           uuid.UUID             `json:"id"`
	Kind         api.CertificationKind `json:"kind"`
	Reason       *string               `json:"reason"`
	Statement    string                `json:"statement"`
	RecordSHA256 string                `json:"record_sha256"`
}

// Inspection is a submitted inspection.
type Inspection struct {
	ID             uuid.UUID          `json:"id"`
	InspectionType api.InspectionType `json:"inspection_type"`
	CompletedAt    time.Time          `json:"completed_at"`
	ReceivedAt     time.Time          `json:"received_at"`
	DefectsFound   int                `json:"defects_found"`
}

// Amendment is a correction to an inspection.
type Amendment struct {
	ID   uuid.UUID `json:"id"`
	Text string    `json:"text"`
}

// Hold is a hold after the event.
type Hold struct {
	ID            uuid.UUID `json:"id"`
	Reason        string    `json:"reason"`
	ReleaseReason *string   `json:"release_reason"`
}

// MissedInspection lists the inspections that a site missed at one deadline.
type MissedInspection struct {
	DeadlineAt  time.Time `json:"deadline_at"`
	Inspections []Missed  `json:"inspections"`
}

// Missed is one of these inspections.
type Missed struct {
	ExpectedInspectionID uuid.UUID          `json:"expected_inspection_id"`
	Vehicle              Vehicle            `json:"vehicle"`
	InspectionType       api.InspectionType `json:"inspection_type"`
	Day                  string             `json:"day"`
}

// Write saves an event about a vehicle, and has it sent after the caller's transaction. The
// payload needs only the parts that depend on its type. Alert is the kind of email that the
// event causes, or "".
func Write(ctx context.Context, tx pgx.Tx, orgID, vehicleID uuid.UUID, actorID *uuid.UUID, alert api.AlertKind, p Payload) error {
	q := db.New(tx)
	vehicle, err := q.EventVehicle(ctx, db.EventVehicleParams{OrgID: orgID, ID: vehicleID})
	if err != nil {
		return fmt.Errorf("read the vehicle of an event: %w", err)
	}
	p.Vehicle = &Vehicle{vehicleID, vehicle.UnitNumber}
	p.Site = Site{vehicle.SiteID, vehicle.SiteName, vehicle.TimeZone}
	if actorID != nil {
		user, err := q.GetUser(ctx, db.GetUserParams{OrgID: orgID, ID: *actorID})
		if err != nil {
			return fmt.Errorf("read the actor of an event: %w", err)
		}
		p.Actor = &Person{user.ID, user.Name}
	}
	return write(ctx, tx, orgID, alert, p)
}

// WriteMissed is Write for the inspections that a site missed at one deadline.
func WriteMissed(ctx context.Context, tx pgx.Tx, orgID uuid.UUID, site Site, at time.Time, m MissedInspection) error {
	return write(ctx, tx, orgID, api.AlertKindMissedInspection, Payload{Type: api.EventTypeInspectionMissed, At: at, Site: site, Missed: &m})
}

func write(ctx context.Context, tx pgx.Tx, orgID uuid.UUID, alert api.AlertKind, p Payload) error {
	id, err := uuid.NewV7()
	if err != nil {
		return err
	}
	p.ID, p.At = id, p.At.UTC()
	payload, err := json.Marshal(p)
	if err != nil {
		return fmt.Errorf("encode an event: %w", err)
	}
	params := db.InsertEventParams{ID: id, OrgID: orgID, Type: string(p.Type), SiteID: p.Site.ID, At: p.At, Payload: payload}
	if alert != "" {
		params.Alert = new(string(alert))
	}
	if err := db.New(tx).InsertEvent(ctx, params); err != nil {
		return fmt.Errorf("save an event: %w", err)
	}
	return Enqueue(ctx, tx, DispatchArgs{OrgID: orgID, EventID: id})
}

// DispatchArgs are the arguments of the job that works out who gets an event.
type DispatchArgs struct {
	OrgID   uuid.UUID `json:"org_id"`
	EventID uuid.UUID `json:"event_id"`
}

// Kind names the job in the queue.
func (DispatchArgs) Kind() string { return "dispatch_event" }

// queue only adds jobs, in the transactions of others, so it needs no database of its own.
var queue = sync.OnceValues(func() (*river.Client[pgx.Tx], error) {
	return river.NewClient(riverpgxv5.New(nil), &river.Config{Logger: slog.New(slog.DiscardHandler)})
})

// Enqueue adds a job that can start once the transaction is saved.
func Enqueue(ctx context.Context, tx pgx.Tx, args river.JobArgs) error {
	client, err := queue()
	if err == nil {
		_, err = client.InsertTx(ctx, tx, args, nil)
	}
	if err != nil {
		return fmt.Errorf("add a job: %w", err)
	}
	return nil
}

// Tries are the most times that an email or a webhook is sent, over a bit more than a day.
const Tries = 9

// NextTry returns when to try again after a failed try, numbered from 1.
func NextTry(c clock.Clock, try int) time.Time {
	waits := [Tries - 1]time.Duration{
		10 * time.Second, time.Minute, 5 * time.Minute, 30 * time.Minute, 2 * time.Hour, 5 * time.Hour, 10 * time.Hour, 10 * time.Hour,
	}
	return c.Now().Add(waits[min(max(try, 1), len(waits))-1])
}
