// SPDX-License-Identifier: AGPL-3.0-or-later

// Package tags manages the tags on vehicles, and the history of where each one was.
package tags

import (
	"context"
	"errors"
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
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/labels"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/tagcrypto"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/users"
)

// These errors and users.InvalidError are the caller's doing. Every other error is a fault.
var (
	ErrNotFound       = errors.New("no such tag in this organization")
	ErrZoneHasTag     = errors.New("this zone already has a tag; replace that one instead")
	ErrInUse          = errors.New("this tag is in another zone; move it on purpose or use another one")
	ErrUnusable       = errors.New("a damaged or retired tag cannot be used again")
	ErrUnassigned     = errors.New("this tag is in no zone, so there is nothing to replace")
	ErrVehicleRetired = errors.New("this vehicle is retired")
)

const (
	maxBatch  = 200
	maxLabels = 1000
)

// Tag is a chip or printed code that marks a zone.
type Tag struct {
	ID            uuid.UUID
	PublicID      string
	Status        api.TagStatus
	CreatedAt     time.Time
	RetiredAt     *time.Time
	RetiredReason *string
	Assignment    *Assignment // nil if it is in no zone now
}

// Assignment is the time that a tag was in a zone. It includes StartedAt but not EndedAt,
// which is nil while the tag is still there.
type Assignment struct {
	ID, TagID, VehicleID, ZoneID uuid.UUID
	StartedAt                    time.Time
	EndedAt                      *time.Time
}

// Place is a zone of a vehicle.
type Place struct {
	VehicleID uuid.UUID `json:"vehicle_id"`
	ZoneID    uuid.UUID `json:"zone_id"`
}

// Filter limits a list of assignments. Nil lets everything through.
type Filter struct {
	TagID, VehicleID, ZoneID *uuid.UUID
	At                       *time.Time // those that held at this time
}

// Store reads and changes tags.
type Store struct {
	Pool  *pgxpool.Pool
	Clock clock.Clock
}

// List returns up to limit tags of an org whose ID comes after the given one. A status
// limits the list to tags that have it.
func (s Store) List(ctx context.Context, orgID uuid.UUID, status *api.TagStatus, after uuid.UUID, limit int32) ([]Tag, error) {
	var found []Tag
	err := s.read(ctx, func(q *db.Queries) error {
		rows, err := q.ListTags(ctx, db.ListTagsParams{OrgID: orgID, AfterID: after, Status: (*string)(status), MaxRows: limit})
		if err != nil {
			return err
		}
		found = make([]Tag, len(rows))
		for i, row := range rows {
			found[i] = tag(db.GetTagsRow(row))
		}
		return addAssignments(ctx, q, orgID, found)
	})
	return found, err
}

// LookUp returns the tag that an address names, wherever the address points.
func (s Store) LookUp(ctx context.Context, orgID uuid.UUID, raw string) (Tag, error) {
	address, err := tagcrypto.ParseAddress(raw)
	if errors.Is(err, tagcrypto.ErrNotTagAddress) {
		return Tag{}, users.InvalidError("this is not the address of a tag")
	}
	found := make([]Tag, 1)
	err = s.read(ctx, func(q *db.Queries) error {
		row, err := q.GetTagByPublicID(ctx, db.GetTagByPublicIDParams{OrgID: orgID, PublicID: address.PublicID})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		} else if err != nil {
			return err
		}
		found[0] = tag(db.GetTagsRow(row))
		return addAssignments(ctx, q, orgID, found)
	})
	return found[0], err
}

// ListAssignments returns up to limit assignments of an org whose ID comes after the given
// one.
func (s Store) ListAssignments(ctx context.Context, orgID uuid.UUID, f Filter, after uuid.UUID, limit int32) ([]Assignment, error) {
	rows, err := db.New(s.Pool).ListTagAssignments(ctx, db.ListTagAssignmentsParams{
		OrgID: orgID, AfterID: after, TagID: f.TagID, VehicleID: f.VehicleID, ZoneID: f.ZoneID, At: f.At, MaxRows: limit,
	})
	found := make([]Assignment, len(rows))
	for i, row := range rows {
		found[i] = Assignment(row)
	}
	return found, err
}

// Labels returns what to print for each of the tags, in the same order.
func (s Store) Labels(ctx context.Context, orgID uuid.UUID, publicURL string, ids []uuid.UUID) ([]labels.Label, error) {
	if len(ids) < 1 || len(ids) > maxLabels {
		return nil, users.InvalidError("choose from 1 to 1000 tags")
	}
	out := make([]labels.Label, len(ids))
	err := s.read(ctx, func(q *db.Queries) error {
		found, err := getTags(ctx, q, orgID, ids)
		if err != nil {
			return err
		}
		var vehicleIDs, zoneIDs []uuid.UUID
		for _, t := range found {
			if t.Assignment != nil {
				vehicleIDs = append(vehicleIDs, t.Assignment.VehicleID)
				zoneIDs = append(zoneIDs, t.Assignment.ZoneID)
			}
		}
		rows, err := q.UnitNumbers(ctx, db.UnitNumbersParams{OrgID: orgID, Ids: vehicleIDs})
		if err != nil {
			return err
		}
		units := make(map[uuid.UUID]string, len(rows))
		for _, row := range rows {
			units[row.ID] = row.UnitNumber
		}
		zones, err := zoneNames(ctx, q, orgID, zoneIDs)
		if err != nil {
			return err
		}
		for i, id := range ids {
			t, ok := found[id]
			if !ok {
				return ErrNotFound
			}
			if !t.usable() {
				return ErrUnusable
			}
			out[i] = labels.Label{Address: tagcrypto.QRAddress(publicURL, t.PublicID), PublicID: t.PublicID}
			if a := t.Assignment; a != nil {
				out[i].Unit, out[i].Zone = units[a.VehicleID], zones[a.ZoneID]
			}
		}
		return nil
	})
	return out, err
}

// Create adds unassigned tags to the actor's org.
func (s Store) Create(ctx context.Context, actor access.Actor, count int) ([]Tag, error) {
	if count < 1 || count > maxBatch {
		return nil, users.InvalidError("count must be from 1 to 200")
	}
	now := s.now()
	created := make([]Tag, count)
	ids, publicIDs := make([]uuid.UUID, count), make([]string, count)
	for i := range created {
		id, err := uuid.NewV7()
		if err != nil {
			return nil, err
		}
		created[i] = Tag{ID: id, PublicID: tagcrypto.NewPublicID(), Status: api.TagStatusUnassigned, CreatedAt: now}
		ids[i], publicIDs[i] = id, created[i].PublicID
	}
	return created, s.change(ctx, actor, func(tx pgx.Tx, q *db.Queries) error {
		if err := q.InsertTags(ctx, db.InsertTagsParams{Ids: ids, OrgID: actor.OrgID, PublicIds: publicIDs, CreatedAt: now}); err != nil {
			return err
		}
		for _, t := range created {
			after := struct {
				PublicID string `json:"public_id"`
			}{t.PublicID}
			if err := s.log(ctx, tx, actor, "created", t.ID, now, nil, after); err != nil {
				return err
			}
		}
		return nil
	})
}

// Assign puts a tag in a zone and returns it. It takes the tag from another zone only if
// move is true.
func (s Store) Assign(ctx context.Context, actor access.Actor, id uuid.UUID, to Place, move bool) (Tag, error) {
	var t Tag
	err := s.change(ctx, actor, func(tx pgx.Tx, q *db.Queries) error {
		var err error
		if t, err = getTag(ctx, q, actor.OrgID, id); err != nil {
			return err
		}
		if a := t.Assignment; a != nil && a.place() == to {
			return nil
		}
		held, err := tagsOnVehicles(ctx, q, actor.OrgID, []uuid.UUID{to.VehicleID})
		if err != nil {
			return err
		}
		if slices.ContainsFunc(held[to.VehicleID], func(other Tag) bool { return other.Assignment.ZoneID == to.ZoneID }) {
			return ErrZoneHasTag
		}
		at, err := s.changeTime(ctx, q, actor.OrgID, to, id)
		if err != nil {
			return err
		}
		t, err = s.put(ctx, tx, q, actor, t, to, move, at)
		return err
	})
	return t, err
}

// Replace retires a tag and puts another one in its zone at the same moment. It returns the
// new tag.
func (s Store) Replace(ctx context.Context, actor access.Actor, oldID, newID uuid.UUID, reason string, move bool) (Tag, error) {
	reason, err := users.CleanName("reason", reason)
	if err != nil {
		return Tag{}, err
	}
	if oldID == newID {
		return Tag{}, users.InvalidError("a tag cannot replace itself")
	}
	var t Tag
	err = s.change(ctx, actor, func(tx pgx.Tx, q *db.Queries) error {
		old, err := getTag(ctx, q, actor.OrgID, oldID)
		if err != nil {
			return err
		}
		if old.Assignment == nil {
			return ErrUnassigned
		}
		if t, err = getTag(ctx, q, actor.OrgID, newID); errors.Is(err, ErrNotFound) {
			return users.InvalidError("there is no tag with the ID in new_tag_id")
		} else if err != nil {
			return err
		}
		to := old.Assignment.place()
		at, err := s.changeTime(ctx, q, actor.OrgID, to, oldID, newID)
		if err != nil {
			return err
		}
		if _, err := s.retire(ctx, tx, q, actor, old, reason, &newID, at); err != nil {
			return err
		}
		t, err = s.put(ctx, tx, q, actor, t, to, move, at)
		return err
	})
	return t, err
}

// Retire takes a tag out of use for good and returns it.
func (s Store) Retire(ctx context.Context, actor access.Actor, id uuid.UUID, reason string) (Tag, error) {
	reason, err := users.CleanName("reason", reason)
	if err != nil {
		return Tag{}, err
	}
	var t Tag
	err = s.change(ctx, actor, func(tx pgx.Tx, q *db.Queries) error {
		if t, err = getTag(ctx, q, actor.OrgID, id); err != nil || t.Status == api.TagStatusRetired {
			return err
		}
		at, err := s.changeTime(ctx, q, actor.OrgID, Place{}, id)
		if err != nil {
			return err
		}
		t, err = s.retire(ctx, tx, q, actor, t, reason, nil, at)
		return err
	})
	return t, err
}

// put moves a tag to a zone that has no tag, and returns the tag.
func (s Store) put(ctx context.Context, tx pgx.Tx, q *db.Queries, actor access.Actor, t Tag, to Place, move bool, at time.Time) (Tag, error) {
	if !t.usable() {
		return Tag{}, ErrUnusable
	}
	if t.Assignment != nil && !move {
		return Tag{}, ErrInUse
	}
	if err := checkPlace(ctx, q, actor.OrgID, to); err != nil {
		return Tag{}, err
	}
	before := t.audited()
	if err := endAssignment(ctx, q, actor.OrgID, t, at); err != nil {
		return Tag{}, err
	}
	id, err := uuid.NewV7()
	if err != nil {
		return Tag{}, err
	}
	t.Assignment = &Assignment{ID: id, TagID: t.ID, VehicleID: to.VehicleID, ZoneID: to.ZoneID, StartedAt: at}
	err = q.InsertTagAssignment(ctx, db.InsertTagAssignmentParams{
		ID: id, OrgID: actor.OrgID, TagID: t.ID, VehicleID: to.VehicleID, ZoneID: to.ZoneID, StartedAt: at,
	})
	if err != nil {
		return Tag{}, err
	}
	t.Status = api.TagStatusActive
	if err := q.SetTagStatus(ctx, db.SetTagStatusParams{Status: string(t.Status), OrgID: actor.OrgID, ID: t.ID}); err != nil {
		return Tag{}, err
	}
	if err := s.log(ctx, tx, actor, "assigned", t.ID, at, before, t.audited()); err != nil {
		return Tag{}, err
	}
	return t, closeRepaired(ctx, tx, q, actor, to, t.ID, at)
}

// retire returns the tag after the change. The new tag is the one that replaces it, if any.
func (s Store) retire(ctx context.Context, tx pgx.Tx, q *db.Queries, actor access.Actor, t Tag, reason string, newID *uuid.UUID, at time.Time) (Tag, error) {
	before := t.audited()
	if err := endAssignment(ctx, q, actor.OrgID, t, at); err != nil {
		return Tag{}, err
	}
	t.Status, t.RetiredAt, t.RetiredReason, t.Assignment = api.TagStatusRetired, &at, &reason, nil
	err := q.SetTagStatus(ctx, db.SetTagStatusParams{
		Status: string(t.Status), RetiredAt: t.RetiredAt, RetiredReason: t.RetiredReason, OrgID: actor.OrgID, ID: t.ID,
	})
	if err != nil {
		return Tag{}, err
	}
	after := t.audited()
	after.Reason, after.ReplacedBy = reason, newID
	return t, s.log(ctx, tx, actor, "retired", t.ID, at, before, after)
}

func endAssignment(ctx context.Context, q *db.Queries, orgID uuid.UUID, t Tag, at time.Time) error {
	if t.Assignment == nil {
		return nil
	}
	return q.EndTagAssignment(ctx, db.EndTagAssignmentParams{EndedAt: &at, OrgID: orgID, ID: t.Assignment.ID})
}

// checkPlace makes sure that a tag is of use there.
func checkPlace(ctx context.Context, q *db.Queries, orgID uuid.UUID, p Place) error {
	vehicle, err := q.GetVehicle(ctx, db.GetVehicleParams{OrgID: orgID, ID: p.VehicleID})
	if errors.Is(err, pgx.ErrNoRows) {
		return users.InvalidError("there is no vehicle with this ID")
	} else if err != nil {
		return err
	}
	if vehicle.Status != string(api.VehicleLifecycleActive) {
		return ErrVehicleRetired
	}
	zones, err := currentZones(ctx, q, orgID, []uuid.UUID{vehicle.TypeID})
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(zones[vehicle.TypeID], func(z Zone) bool { return z.ID == p.ZoneID }) {
		return users.InvalidError("the current templates of this vehicle have no zone with this ID")
	}
	return nil
}

// changeTime returns the time for a change to the tags and the place. It is never before
// their last change, even if someone set the server's clock back, so that the history has
// no overlaps.
func (s Store) changeTime(ctx context.Context, q *db.Queries, orgID uuid.UUID, p Place, tagIDs ...uuid.UUID) (time.Time, error) {
	last, err := q.LastTagChange(ctx, db.LastTagChangeParams{OrgID: orgID, TagIds: tagIDs, VehicleID: p.VehicleID, ZoneID: p.ZoneID})
	if now := s.now(); now.After(last) {
		return now, err
	}
	return last, err
}

func getTag(ctx context.Context, q *db.Queries, orgID, id uuid.UUID) (Tag, error) {
	found, err := getTags(ctx, q, orgID, []uuid.UUID{id})
	if err != nil {
		return Tag{}, err
	}
	t, ok := found[id]
	if !ok {
		return Tag{}, ErrNotFound
	}
	return t, nil
}

// getTags leaves out the IDs that are not tags of the org.
func getTags(ctx context.Context, q *db.Queries, orgID uuid.UUID, ids []uuid.UUID) (map[uuid.UUID]Tag, error) {
	rows, err := q.GetTags(ctx, db.GetTagsParams{OrgID: orgID, Ids: ids})
	if err != nil {
		return nil, err
	}
	list := make([]Tag, len(rows))
	for i, row := range rows {
		list[i] = tag(row)
	}
	if err := addAssignments(ctx, q, orgID, list); err != nil {
		return nil, err
	}
	found := make(map[uuid.UUID]Tag, len(list))
	for _, t := range list {
		found[t.ID] = t
	}
	return found, nil
}

func addAssignments(ctx context.Context, q *db.Queries, orgID uuid.UUID, list []Tag) error {
	ids := make([]uuid.UUID, len(list))
	for i, t := range list {
		ids[i] = t.ID
	}
	open, err := q.OpenTagAssignments(ctx, db.OpenTagAssignmentsParams{OrgID: orgID, TagIds: ids})
	if err != nil {
		return err
	}
	byTag := make(map[uuid.UUID]*Assignment, len(open))
	for _, row := range open {
		a := Assignment(row)
		byTag[a.TagID] = &a
	}
	for i := range list {
		list[i].Assignment = byTag[list[i].ID]
	}
	return nil
}

func tag(row db.GetTagsRow) Tag {
	return Tag{
		ID: row.ID, PublicID: row.PublicID, Status: api.TagStatus(row.Status), CreatedAt: row.CreatedAt,
		RetiredAt: row.RetiredAt, RetiredReason: row.RetiredReason,
	}
}

func (t Tag) usable() bool {
	return t.Status == api.TagStatusUnassigned || t.Status == api.TagStatusActive
}

func (a Assignment) place() Place { return Place{a.VehicleID, a.ZoneID} }

// audited is what the audit log keeps of a tag.
type audited struct {
	Status     api.TagStatus `json:"status"`
	VehicleID  *uuid.UUID    `json:"vehicle_id,omitempty"`
	ZoneID     *uuid.UUID    `json:"zone_id,omitempty"`
	Reason     string        `json:"reason,omitempty"`
	ReplacedBy *uuid.UUID    `json:"replaced_by_tag_id,omitempty"`
}

func (t Tag) audited() audited {
	out := audited{Status: t.Status}
	if a := t.Assignment; a != nil {
		out.VehicleID, out.ZoneID = &a.VehicleID, &a.ZoneID
	}
	return out
}

// read gives several queries the same view of the database.
func (s Store) read(ctx context.Context, do func(*db.Queries) error) error {
	return pgx.BeginTxFunc(ctx, s.Pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		return do(db.New(tx))
	})
}

// change runs a change to the actor's tags. Changes to one org, including those to its
// vehicles and templates, happen one at a time, so what each one reads stays true until it
// is saved.
func (s Store) change(ctx context.Context, actor access.Actor, do func(pgx.Tx, *db.Queries) error) error {
	return pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		q := db.New(tx)
		if err := q.LockOrg(ctx, actor.OrgID); err != nil {
			return err
		}
		return do(tx, q)
	})
}

func (s Store) log(ctx context.Context, tx pgx.Tx, actor access.Actor, verb string, id uuid.UUID, at time.Time, before, after any) error {
	return audit.Write(ctx, tx, audit.Entry{
		OrgID: actor.OrgID, Actor: audit.User(actor.UserID), Action: "tag." + verb,
		Target: audit.Target{Kind: "tag", ID: id}, At: at, Before: before, After: after,
	})
}

// now leaves out what Postgres does not store, so that a time reads the same later.
func (s Store) now() time.Time { return s.Clock.Now().Truncate(time.Microsecond) }
