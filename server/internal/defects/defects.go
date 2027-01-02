// SPDX-License-Identifier: AGPL-3.0-or-later

// Package defects tracks each reported defect until it is dealt with. Its history is a list of
// events that is only added to.
package defects

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/access"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/audit"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/clock"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/db"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/events"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/users"
)

// These errors and users.InvalidError are the caller's doing. Every other error is a fault.
var (
	ErrNotFound           = errors.New("no such defect in this organization")
	ErrChanged            = errors.New("someone else changed this defect; read it again")
	ErrNotPending         = errors.New("this defect is resolved or closed; reopen it first")
	ErrVehicleRetired     = errors.New("this vehicle is retired")
	ErrLowering           = errors.New("only a manager or admin can lower the severity of a safety defect")
	ErrChangeNotAllowed   = errors.New("a defect cannot go from its status to this one")
	ErrNeedsCertification = errors.New("only a signed certification can resolve a defect")
	ErrNotConfirmed       = errors.New("signing needs a password that was entered in the last few minutes")
	ErrStatementChanged   = errors.New("the statement has a new wording; read it again")
	ErrNeedsReview        = errors.New("a defect is closed only when the next driver signs the review")
)

const (
	maxParts    = 100
	maxHours    = 1000
	maxQuantity = 1e6
	maxMeter    = 1e9
	maxTime     = 1 << 53 // microseconds from 1970, about 285 years; a phone's clock can be far off
)

// Defect is a problem with a vehicle, as it is now.
type Defect struct {
	ID, VehicleID uuid.UUID
	Component     *Component // nil if a manager did not name one
	State
	Revision     int32 // the number of the latest event
	ReportedAt   time.Time
	ReportedBy   uuid.UUID
	InspectionID *uuid.UUID // nil if a manager reported it
	Note         string
	PhotoIDs     []uuid.UUID
	// NoPhotoReason is why the driver took no photo. Nil if they gave no reason.
	NoPhotoReason *api.NoPhotoReason
	// LastCertification counts only while the defect is not pending. Nil if there never was one.
	LastCertification *Certification
}

// Component is what has the defect, with the names it had when that was reported.
type Component struct {
	ID             uuid.UUID
	ZoneName, Name string
}

// Event is something that happened to a defect.
type Event struct {
	Number       int32
	Kind         api.DefectEventKind
	ActorID      *uuid.UUID // nil if the server did it
	At           time.Time
	Status       *api.DefectStatus
	Severity     *api.DefectSeverity
	AssigneeID   *uuid.UUID
	Text         *string
	InspectionID *uuid.UUID
	PhotoIDs     []uuid.UUID
	// NoPhotoReason is why the driver took no photo. Nil if they gave no reason.
	NoPhotoReason *api.NoPhotoReason
	Work          *api.DefectWork
	// CertificationID is set if the event resolved the defect.
	CertificationID *uuid.UUID
	// ReviewID is set if the event closed the defect.
	ReviewID *uuid.UUID
}

// API returns the event as the API sends it, which is also how a certification signs it.
func (e Event) API() api.DefectEvent {
	return api.DefectEvent{
		Number: int(e.Number), Kind: e.Kind, ActorId: e.ActorID, At: e.At.UTC(), Status: e.Status, Severity: e.Severity,
		AssigneeId: e.AssigneeID, Text: e.Text, InspectionId: e.InspectionID, PhotoIds: e.PhotoIDs,
		NoPhotoReason: e.NoPhotoReason, Work: e.Work,
		CertificationId: e.CertificationID, ReviewId: e.ReviewID,
	}
}

// Detail is a defect with its whole history.
type Detail struct {
	Defect
	Events         []Event
	Certifications []Certification // the oldest first
}

// Filter limits a list. Nil lets everything through.
type Filter struct {
	Statuses                                 []string
	Severity                                 *api.DefectSeverity
	SiteID, VehicleID, ComponentID, Assignee *uuid.UUID
	ComponentName                            *string    // a part of it, ignoring case
	From, To                                 *time.Time // From is included, To is not
}

// Counts says how many defects still have to be dealt with, and how many do not.
type Counts struct{ Pending, Fixed int64 }

// New holds the details of a defect that a manager reports.
type New struct {
	VehicleID   uuid.UUID
	ComponentID *uuid.UUID
	Severity    api.DefectSeverity
	Note        string
	PhotoIDs    []uuid.UUID
}

// Work is what someone did about a defect.
type Work struct {
	Description              string
	Parts                    []api.DefectPart
	LaborHours, MeterReading *float64
	PhotoIDs                 []uuid.UUID
}

// Store reads and changes defects.
type Store struct {
	Pool  *pgxpool.Pool
	Clock clock.Clock
}

// Position is a place in a list. It keeps what the list is sorted by, because the severity of
// the defect that was there can change before someone asks for the next page.
type Position struct {
	Minor      bool
	ReportedAt time.Time
	ID         uuid.UUID
}

// Position returns the place of a defect in a list.
func (d Defect) Position() Position {
	return Position{d.Severity != api.DefectSeveritySafety, d.ReportedAt, d.ID}
}

// String returns a cursor for ParsePosition.
func (p Position) String() string {
	severity := api.DefectSeveritySafety
	if p.Minor {
		severity = api.DefectSeverityMinor
	}
	return fmt.Sprintf("%s_%d_%s", severity, p.ReportedAt.UnixMicro(), p.ID)
}

// ParsePosition reads what String returned.
func ParsePosition(cursor string) (Position, error) {
	wrong := users.InvalidError("cursor must be the next_cursor of an earlier page")
	parts := strings.Split(cursor, "_")
	if len(parts) != 3 || !api.DefectSeverity(parts[0]).Valid() {
		return Position{}, wrong
	}
	at, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil || at < -maxTime || at > maxTime {
		return Position{}, wrong
	}
	id, err := uuid.Parse(parts[2])
	if err != nil {
		return Position{}, wrong
	}
	return Position{parts[0] != string(api.DefectSeveritySafety), time.UnixMicro(at), id}, nil
}

// List returns up to limit defects of an org. It starts after the given position, or at the
// first defect if that is nil.
func (s Store) List(ctx context.Context, orgID uuid.UUID, f Filter, order api.DefectOrder, after *Position, limit int32) ([]Defect, error) {
	params := db.ListDefectsParams{
		OrgID: orgID, Statuses: f.Statuses, Severity: (*string)(f.Severity), SiteID: f.SiteID, VehicleID: f.VehicleID,
		ComponentID: f.ComponentID, ComponentName: f.ComponentName, AssigneeID: f.Assignee, FromTime: f.From, ToTime: f.To,
		Newest: order == api.DefectOrderNewest, MaxRows: limit,
	}
	if after != nil {
		params.AfterMinor, params.AfterTime, params.AfterID = &after.Minor, &after.ReportedAt, &after.ID
	}
	var found []Defect
	err := s.reading(ctx, func(q *db.Queries) error {
		rows, err := q.ListDefects(ctx, params)
		if err != nil {
			return err
		}
		ids := make([]uuid.UUID, len(rows))
		for i, row := range rows {
			ids[i] = row.ID
		}
		signed, err := Certifications(ctx, q, orgID, ids...)
		if err != nil {
			return err
		}
		found = make([]Defect, len(rows))
		for i, row := range rows {
			found[i] = defect(db.GetDefectRow(row), signed[row.ID])
		}
		return nil
	})
	return found, err
}

// Count returns how many defects of an org the filter lets through, whatever its statuses.
func (s Store) Count(ctx context.Context, orgID uuid.UUID, f Filter) (Counts, error) {
	row, err := db.New(s.Pool).CountDefects(ctx, db.CountDefectsParams{
		OrgID: orgID, Severity: (*string)(f.Severity), SiteID: f.SiteID, VehicleID: f.VehicleID,
		ComponentID: f.ComponentID, ComponentName: f.ComponentName, AssigneeID: f.Assignee, FromTime: f.From, ToTime: f.To,
	})
	return Counts(row), err
}

// Get returns one defect of an org.
func (s Store) Get(ctx context.Context, orgID, id uuid.UUID) (Detail, error) {
	var found Detail
	err := s.reading(ctx, func(q *db.Queries) error {
		var err error
		found, err = detail(ctx, q, orgID, id)
		return err
	})
	return found, err
}

// Read is Get for a caller with its own transaction.
func Read(ctx context.Context, q *db.Queries, orgID, id uuid.UUID) (Detail, error) {
	return detail(ctx, q, orgID, id)
}

// reading runs queries that all see the same moment.
func (s Store) reading(ctx context.Context, do func(*db.Queries) error) error {
	return pgx.BeginTxFunc(ctx, s.Pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		return do(db.New(tx))
	})
}

// Create reports a defect that no inspection found.
func (s Store) Create(ctx context.Context, actor access.Actor, n New) (Detail, error) {
	if !n.Severity.Valid() {
		return Detail{}, users.InvalidError("there is no severity with this name")
	}
	note, err := users.CleanText("note", n.Note)
	if err != nil {
		return Detail{}, err
	}
	photos, err := cleanPhotos(n.PhotoIDs)
	if err != nil {
		return Detail{}, err
	}
	id, err := uuid.NewV7()
	if err != nil {
		return Detail{}, err
	}
	var created Detail
	err = s.locked(ctx, actor, func(tx pgx.Tx, q *db.Queries) error {
		vehicle, err := q.GetVehicle(ctx, db.GetVehicleParams{OrgID: actor.OrgID, ID: n.VehicleID})
		if errors.Is(err, pgx.ErrNoRows) {
			return users.InvalidError("there is no vehicle with this ID")
		} else if err != nil {
			return err
		}
		if vehicle.Status != string(api.VehicleLifecycleActive) {
			return ErrVehicleRetired
		}
		now := s.now()
		d := Defect{ID: id, VehicleID: n.VehicleID, ReportedAt: now}
		if n.ComponentID != nil {
			names, err := q.ComponentNames(ctx, db.ComponentNamesParams{ComponentID: n.ComponentID.String(), OrgID: actor.OrgID, TypeID: vehicle.TypeID})
			if errors.Is(err, pgx.ErrNoRows) {
				return users.InvalidError("the templates of this vehicle have no component with this ID")
			} else if err != nil {
				return err
			}
			d.Component = &Component{*n.ComponentID, names.ZoneName, names.ComponentName}
		}
		if err := insert(ctx, tx, q, actor.OrgID, d, reported(actor.UserID, now, n.Severity, note, photos)); err != nil {
			return err
		}
		created, err = detail(ctx, q, actor.OrgID, id)
		return err
	})
	return created, err
}

// ChangeStatus starts, pauses, stops or reopens work. It can neither resolve nor close a
// defect.
func (s Store) ChangeStatus(ctx context.Context, actor access.Actor, id uuid.UUID, revision int, to api.DefectStatus, reason string) (Detail, error) {
	if !to.Valid() {
		return Detail{}, users.InvalidError("there is no defect status with this name")
	}
	text, err := optionalText("reason", reason)
	if err != nil {
		return Detail{}, err
	}
	return s.change(ctx, actor, id, revision, func(_ *db.Queries, d Defect) (*Event, error) {
		if err := checkChange(d.Status, to, orEmpty(text)); err != nil {
			return nil, err
		}
		return &Event{Kind: api.DefectEventKindStatusChanged, Status: &to, Text: text}, nil
	})
}

// ChangeSeverity sets the severity. Only managers and admins can lower it from safety, and
// only with a reason.
func (s Store) ChangeSeverity(ctx context.Context, actor access.Actor, id uuid.UUID, revision int, to api.DefectSeverity, reason string) (Detail, error) {
	if !to.Valid() {
		return Detail{}, users.InvalidError("there is no severity with this name")
	}
	text, err := optionalText("reason", reason)
	if err != nil {
		return Detail{}, err
	}
	return s.change(ctx, actor, id, revision, func(_ *db.Queries, d Defect) (*Event, error) {
		if !d.pending() {
			return nil, ErrNotPending
		}
		if d.Severity == to {
			return nil, nil
		}
		if d.Severity == api.DefectSeveritySafety {
			if !access.Role(api.RoleManager).Allows(actor) {
				return nil, ErrLowering
			}
			if text == nil {
				return nil, users.InvalidError("lowering the severity of a safety defect needs a reason")
			}
		}
		return &Event{Kind: api.DefectEventKindSeverityChanged, Severity: &to, Text: text}, nil
	})
}

// Assign gives a defect to a user, or to nobody if the ID is nil.
func (s Store) Assign(ctx context.Context, actor access.Actor, id uuid.UUID, revision int, to *uuid.UUID) (Detail, error) {
	return s.change(ctx, actor, id, revision, func(q *db.Queries, d Defect) (*Event, error) {
		if !d.pending() {
			return nil, ErrNotPending
		}
		if to == nil && d.AssigneeID == nil || to != nil && d.AssigneeID != nil && *to == *d.AssigneeID {
			return nil, nil
		}
		if to != nil {
			user, err := q.GetUser(ctx, db.GetUserParams{OrgID: actor.OrgID, ID: *to})
			if errors.Is(err, pgx.ErrNoRows) {
				return nil, users.InvalidError("there is no user with this ID")
			} else if err != nil {
				return nil, err
			}
			canRepair := slices.ContainsFunc(user.Roles, func(role string) bool { return role != string(api.RoleDriver) })
			if !user.Active || !canRepair {
				return nil, users.InvalidError("a defect can only be assigned to an active mechanic, manager or admin")
			}
		}
		return &Event{Kind: api.DefectEventKindAssigned, AssigneeID: to}, nil
	})
}

// Comment adds a comment, whatever the status.
func (s Store) Comment(ctx context.Context, actor access.Actor, id uuid.UUID, revision int, text string) (Detail, error) {
	text, err := users.CleanText("text", text)
	if err != nil {
		return Detail{}, err
	}
	return s.change(ctx, actor, id, revision, func(*db.Queries, Defect) (*Event, error) {
		return &Event{Kind: api.DefectEventKindCommented, Text: &text}, nil
	})
}

// RecordWork adds what someone did about the defect. It does not change the status.
func (s Store) RecordWork(ctx context.Context, actor access.Actor, id uuid.UUID, revision int, w Work) (Detail, error) {
	w, err := w.cleaned()
	if err != nil {
		return Detail{}, err
	}
	return s.change(ctx, actor, id, revision, func(q *db.Queries, d Defect) (*Event, error) {
		if !d.pending() {
			return nil, ErrNotPending
		}
		work := api.DefectWork{Parts: w.Parts, LaborHours: w.LaborHours, MeterReading: w.MeterReading}
		if w.MeterReading != nil {
			// The vehicle's unit can change later.
			vehicle, err := q.GetVehicle(ctx, db.GetVehicleParams{OrgID: actor.OrgID, ID: d.VehicleID})
			if err != nil {
				return nil, err
			}
			work.MeterUnit = new(api.MeterUnit(vehicle.MeterUnit))
		}
		return &Event{Kind: api.DefectEventKindWorkRecorded, Text: &w.Description, PhotoIDs: w.PhotoIDs, Work: &work}, nil
	})
}

func (w Work) cleaned() (Work, error) {
	var err error
	if w.Description, err = users.CleanText("description", w.Description); err != nil {
		return Work{}, err
	}
	if len(w.Parts) > maxParts {
		return Work{}, users.InvalidError(fmt.Sprintf("there can be up to %d parts", maxParts))
	}
	w.Parts = append([]api.DefectPart{}, w.Parts...)
	for i, p := range w.Parts {
		if w.Parts[i].Name, err = users.CleanName(fmt.Sprintf("name of part %d", i+1), p.Name); err != nil {
			return Work{}, err
		}
		if p.Quantity <= 0 || p.Quantity > maxQuantity {
			return Work{}, users.InvalidError(fmt.Sprintf("the quantity of part %d must be more than 0 and at most %d", i+1, int(maxQuantity)))
		}
	}
	if h := w.LaborHours; h != nil && (*h < 0 || *h > maxHours) {
		return Work{}, users.InvalidError(fmt.Sprintf("the labor hours must be from 0 to %d", maxHours))
	}
	if m := w.MeterReading; m != nil && (*m < 0 || *m > maxMeter) {
		return Work{}, users.InvalidError(fmt.Sprintf("the meter reading must be from 0 to %d", int(maxMeter)))
	}
	w.PhotoIDs, err = cleanPhotos(w.PhotoIDs)
	return w, err
}

// Report is a defect in a submitted inspection.
type Report struct {
	ID        uuid.UUID
	Existing  *uuid.UUID // the defect that the driver says this is
	Component Component
	Severity  api.DefectSeverity
	Note      string
	PhotoIDs  []uuid.UUID
	// NoPhotoReason is why the driver took no photo. Nil if they gave no reason.
	NoPhotoReason *api.NoPhotoReason
}

// Inspection is where reports come from.
type Inspection struct {
	ID, OrgID, VehicleID, DriverID uuid.UUID
	CompletedAt, ReceivedAt        time.Time
}

// AddReports saves the defects of a new inspection in its transaction, which must hold the
// org's lock. A problem that was already reported becomes an event of that defect. If that is
// not possible, it becomes a new defect, because a report must never be lost or refused: the
// defect may have been resolved while the phone was offline. The result has the defect that
// each report became or was added to.
func AddReports(ctx context.Context, tx pgx.Tx, in Inspection, reports []Report) (map[uuid.UUID]uuid.UUID, error) {
	q := db.New(tx)
	tracked := make(map[uuid.UUID]uuid.UUID, len(reports))
	for _, r := range reports {
		event := reported(in.DriverID, in.ReceivedAt, r.Severity, r.Note, r.PhotoIDs)
		event.InspectionID, event.NoPhotoReason = &in.ID, r.NoPhotoReason
		if r.Existing != nil {
			d, err := detail(ctx, q, in.OrgID, *r.Existing)
			if err != nil && !errors.Is(err, ErrNotFound) {
				return nil, err
			}
			if err == nil && d.covers(in.VehicleID, r) {
				event.Kind, event.Status, event.Severity = api.DefectEventKindStillPresent, nil, nil
				if err := add(ctx, tx, q, in.OrgID, d.Defect, event); err != nil {
					return nil, err
				}
				tracked[r.ID] = d.ID
				continue
			}
		}
		d := Defect{ID: r.ID, VehicleID: in.VehicleID, Component: &r.Component, ReportedAt: in.CompletedAt}
		if err := insert(ctx, tx, q, in.OrgID, d, event); err != nil {
			return nil, err
		}
		tracked[r.ID] = r.ID
	}
	return tracked, nil
}

// covers reports whether a new report can be added to this defect. It must not hide a safety
// problem behind a minor defect, unless a manager lowered the severity of just that problem.
func (d Detail) covers(vehicleID uuid.UUID, r Report) bool {
	if !d.pending() || d.VehicleID != vehicleID || d.Component != nil && d.Component.ID != r.Component.ID {
		return false
	}
	if r.Severity != api.DefectSeveritySafety || d.Severity == api.DefectSeveritySafety {
		return true
	}
	// Only a manager can make it minor again after it was reported or raised.
	return d.Component != nil && slices.ContainsFunc(d.Events, func(e Event) bool { return e.Kind == api.DefectEventKindSeverityChanged })
}

func reported(by uuid.UUID, at time.Time, severity api.DefectSeverity, note string, photos []uuid.UUID) Event {
	return Event{
		Kind: api.DefectEventKindReported, ActorID: &by, At: at,
		Status: new(api.DefectStatusOpen), Severity: &severity, Text: &note, PhotoIDs: photos,
	}
}

// insert saves a new defect with its first event.
func insert(ctx context.Context, tx pgx.Tx, q *db.Queries, orgID uuid.UUID, d Defect, first Event) error {
	d.State, d.Revision, first.Number = d.after(first), 1, 1
	params := db.InsertDefectParams{
		ID: d.ID, OrgID: orgID, VehicleID: d.VehicleID, ReportedAt: d.ReportedAt,
		Status: string(d.Status), Severity: string(d.Severity), Revision: d.Revision,
	}
	if c := d.Component; c != nil {
		params.ComponentID, params.ZoneName, params.ComponentName = &c.ID, &c.ZoneName, &c.Name
	}
	if err := q.InsertDefect(ctx, params); err != nil {
		return err
	}
	if err := insertEvent(ctx, q, orgID, d.ID, first); err != nil {
		return err
	}
	d.Note = orEmpty(first.Text)
	if err := announce(ctx, tx, orgID, d, first, api.EventTypeDefectReported); err != nil {
		return err
	}
	return log(ctx, tx, orgID, *first.ActorID, d.ID, first, nil, d.audited())
}

// add saves the next event of a defect, which has an actor, and what it changes.
func add(ctx context.Context, tx pgx.Tx, q *db.Queries, orgID uuid.UUID, d Defect, e Event) error {
	return addFor(ctx, tx, q, orgID, *e.ActorID, d, e)
}

// addFor does the same for an event that may have no actor. The audit log then names the person
// who caused it.
func addFor(ctx context.Context, tx pgx.Tx, q *db.Queries, orgID, cause uuid.UUID, d Defect, e Event) error {
	before := d.audited()
	d.State, d.Revision = d.after(e), d.Revision+1
	e.Number = d.Revision
	if err := insertEvent(ctx, q, orgID, d.ID, e); err != nil {
		return err
	}
	err := q.UpdateDefect(ctx, db.UpdateDefectParams{
		Status: string(d.Status), Severity: string(d.Severity), AssigneeID: d.AssigneeID, Revision: d.Revision, OrgID: orgID, ID: d.ID,
	})
	if err != nil {
		return err
	}
	if err := announce(ctx, tx, orgID, d, e, api.EventTypeDefectChanged); err != nil {
		return err
	}
	return log(ctx, tx, orgID, cause, d.ID, e, before, d.audited())
}

// announce tells webhooks about an event of a defect, which has already changed the defect. It
// also causes an email if the defect was just reported as a safety defect, or raised to one.
func announce(ctx context.Context, tx pgx.Tx, orgID uuid.UUID, d Defect, e Event, as api.EventType) error {
	var alert api.AlertKind
	if e.Severity != nil && *e.Severity == api.DefectSeveritySafety {
		alert = api.AlertKindSafetyDefect
	}
	change := e.API()
	return events.Write(ctx, tx, orgID, d.VehicleID, e.ActorID, alert, events.Payload{
		Type: as, At: e.At, Defect: d.announced(), Change: &change,
	})
}

func (d Defect) announced() *events.Defect {
	a := events.Defect{
		ID: d.ID, Status: d.Status, Severity: d.Severity, Revision: d.Revision, AssigneeID: d.AssigneeID,
		ReportedAt: d.ReportedAt.UTC(), Note: d.Note,
	}
	if d.Component != nil {
		a.ZoneName, a.ComponentName = &d.Component.ZoneName, &d.Component.Name
	}
	return &a
}

func insertEvent(ctx context.Context, q *db.Queries, orgID, id uuid.UUID, e Event) error {
	params := db.InsertDefectEventParams{
		OrgID: orgID, DefectID: id, Number: e.Number, Kind: string(e.Kind), ActorID: e.ActorID, At: e.At,
		Status: (*string)(e.Status), Severity: (*string)(e.Severity), AssigneeID: e.AssigneeID, Text: e.Text,
		InspectionID: e.InspectionID, PhotoIds: append([]uuid.UUID{}, e.PhotoIDs...), NoPhotoReason: (*string)(e.NoPhotoReason),
		CertificationID: e.CertificationID, ReviewID: e.ReviewID,
	}
	if e.Work != nil {
		var err error
		if params.Work, err = json.Marshal(e.Work); err != nil {
			return err
		}
	}
	return q.InsertDefectEvent(ctx, params)
}

// change adds the event that decide returns, if any, unless the defect is no longer at the
// revision that the actor saw.
func (s Store) change(ctx context.Context, actor access.Actor, id uuid.UUID, revision int, decide func(*db.Queries, Defect) (*Event, error)) (Detail, error) {
	var after Detail
	err := s.locked(ctx, actor, func(tx pgx.Tx, q *db.Queries) error {
		d, err := get(ctx, q, actor.OrgID, id)
		if err != nil {
			return err
		}
		if int(d.Revision) != revision {
			return ErrChanged
		}
		e, err := decide(q, d)
		if err != nil {
			return err
		}
		if e != nil {
			e.ActorID, e.At = &actor.UserID, s.now()
			if err := add(ctx, tx, q, actor.OrgID, d, *e); err != nil {
				return err
			}
		}
		after, err = detail(ctx, q, actor.OrgID, id)
		return err
	})
	return after, err
}

// locked runs a change to the actor's org. These happen one at a time, so what each one reads
// stays true until it is saved.
func (s Store) locked(ctx context.Context, actor access.Actor, do func(pgx.Tx, *db.Queries) error) error {
	return pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		q := db.New(tx)
		if err := q.LockOrg(ctx, actor.OrgID); err != nil {
			return err
		}
		return do(tx, q)
	})
}

// get returns a defect without its certifications.
func get(ctx context.Context, q *db.Queries, orgID, id uuid.UUID) (Defect, error) {
	row, err := q.GetDefect(ctx, db.GetDefectParams{OrgID: orgID, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return Defect{}, ErrNotFound
	} else if err != nil {
		return Defect{}, err
	}
	return defect(row, nil), nil
}

// defect relies on the database, which makes sure that a first event has an actor and a text,
// and that a component has names. The certifications are the oldest first.
func defect(row db.GetDefectRow, signed []Certification) Defect {
	d := Defect{
		ID: row.ID, VehicleID: row.VehicleID, Revision: row.Revision,
		State:      State{api.DefectStatus(row.Status), api.DefectSeverity(row.Severity), row.AssigneeID},
		ReportedAt: row.ReportedAt, ReportedBy: *row.ActorID, InspectionID: row.InspectionID, Note: *row.Text, PhotoIDs: row.PhotoIds,
		NoPhotoReason: (*api.NoPhotoReason)(row.NoPhotoReason),
	}
	if row.ComponentID != nil {
		d.Component = &Component{*row.ComponentID, *row.ZoneName, *row.ComponentName}
	}
	if len(signed) > 0 {
		d.LastCertification = &signed[len(signed)-1]
	}
	return d
}

func detail(ctx context.Context, q *db.Queries, orgID, id uuid.UUID) (Detail, error) {
	row, err := q.GetDefect(ctx, db.GetDefectParams{OrgID: orgID, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return Detail{}, ErrNotFound
	} else if err != nil {
		return Detail{}, err
	}
	rows, err := q.ListDefectEvents(ctx, db.ListDefectEventsParams{OrgID: orgID, DefectID: id})
	if err != nil {
		return Detail{}, err
	}
	signed, err := Certifications(ctx, q, orgID, id)
	if err != nil {
		return Detail{}, err
	}
	found := Detail{defect(row, signed[id]), make([]Event, len(rows)), signed[id]}
	for i, row := range rows {
		found.Events[i] = Event{
			Number: row.Number, Kind: api.DefectEventKind(row.Kind), ActorID: row.ActorID, At: row.At,
			Status: (*api.DefectStatus)(row.Status), Severity: (*api.DefectSeverity)(row.Severity), AssigneeID: row.AssigneeID,
			Text: row.Text, InspectionID: row.InspectionID, PhotoIDs: row.PhotoIds,
			NoPhotoReason: (*api.NoPhotoReason)(row.NoPhotoReason), CertificationID: row.CertificationID, ReviewID: row.ReviewID,
		}
		if row.Work != nil {
			if err := json.Unmarshal(row.Work, &found.Events[i].Work); err != nil {
				return Detail{}, fmt.Errorf("read work on a defect: %w", err)
			}
		}
	}
	return found, nil
}

// audited is what the audit log keeps of a defect. Notes and comments are in its events.
type audited struct {
	Revision   int32              `json:"revision"`
	Status     api.DefectStatus   `json:"status"`
	Severity   api.DefectSeverity `json:"severity"`
	AssigneeID *uuid.UUID         `json:"assignee_id,omitempty"`
	Reason     string             `json:"reason,omitempty"`
}

func (d Defect) audited() audited {
	return audited{Revision: d.Revision, Status: d.Status, Severity: d.Severity, AssigneeID: d.AssigneeID}
}

func log(ctx context.Context, tx pgx.Tx, orgID, userID, id uuid.UUID, e Event, before any, after audited) error {
	if e.Kind == api.DefectEventKindStatusChanged || e.Kind == api.DefectEventKindSeverityChanged {
		after.Reason = orEmpty(e.Text)
	}
	return audit.Write(ctx, tx, audit.Entry{
		OrgID: orgID, Actor: audit.User(userID), Action: "defect." + string(e.Kind),
		Target: audit.Target{Kind: "defect", ID: id}, At: e.At, Before: before, After: after,
	})
}

// cleanPhotos returns the IDs sorted and without repeats.
func cleanPhotos(ids []uuid.UUID) ([]uuid.UUID, error) {
	ids = slices.Clone(ids)
	if slices.ContainsFunc(ids, func(id uuid.UUID) bool { return id.Version() != 7 || id.Variant() != uuid.RFC4122 }) {
		return nil, users.InvalidError("the ID of a photo must be a UUIDv7")
	}
	slices.SortFunc(ids, func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
	return slices.Compact(ids), nil
}

// optionalText returns nil if there is no text.
func optionalText(field, text string) (*string, error) {
	if strings.TrimSpace(text) == "" {
		return nil, nil
	}
	text, err := users.CleanText(field, text)
	return &text, err
}

func orEmpty(text *string) string {
	if text == nil {
		return ""
	}
	return *text
}

// now leaves out what Postgres does not store, so that a time reads the same later.
func (s Store) now() time.Time { return s.Clock.Now().Truncate(time.Microsecond) }
