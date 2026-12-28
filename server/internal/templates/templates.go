// SPDX-License-Identifier: AGPL-3.0-or-later

// Package templates manages what is inspected where: one draft per vehicle type and
// inspection type, and the numbered versions published from it.
package templates

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/access"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/audit"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/clock"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/db"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/users"
)

// These errors, UncoveredError and users.InvalidError are the caller's doing. Every other
// error is a fault.
var (
	ErrNotFound          = errors.New("no such template in this organization")
	ErrDraftExists       = errors.New("this vehicle type already has a draft for this inspection type")
	ErrDraftChanged      = errors.New("someone saved this draft since you opened it; read it again before you change it")
	ErrDraftIncomplete   = errors.New("a template needs at least one zone, and each zone needs at least one component")
	ErrInspectionNotUsed = errors.New("this vehicle type does not have inspections of this type")
)

// UncoveredError holds the required items that are neither covered nor confirmed.
type UncoveredError []api.FmcsaItem

func (e UncoveredError) Error() string { return "the template does not cover every required item" }

// Draft is a template that admins can still change. Lists leave out its content.
type Draft struct {
	ID, TypeID     uuid.UUID
	InspectionType api.InspectionType
	Revision       int32 // goes up with each change
	UpdatedAt      time.Time
	Content        Content
}

// Version is a published template, which never changes. Lists leave out its content.
type Version struct {
	ID, TypeID     uuid.UUID
	InspectionType api.InspectionType
	Number         int32
	RuleSet        api.RuleSet // the one it was published under
	PublishedAt    time.Time
	Content        Content
}

// Filter limits a list. Nil lets everything through.
type Filter struct {
	TypeID         *uuid.UUID
	InspectionType *api.InspectionType
}

// Store reads and changes templates.
type Store struct {
	Pool  *pgxpool.Pool
	Clock clock.Clock
}

// ListDrafts returns up to limit drafts of an org whose ID comes after the given one.
func (s Store) ListDrafts(ctx context.Context, orgID uuid.UUID, f Filter, after uuid.UUID, limit int32) ([]Draft, error) {
	rows, err := db.New(s.Pool).ListTemplateDrafts(ctx, db.ListTemplateDraftsParams{
		OrgID: orgID, AfterID: after, TypeID: f.TypeID, InspectionType: (*string)(f.InspectionType), MaxRows: limit,
	})
	if err != nil {
		return nil, err
	}
	found := make([]Draft, len(rows))
	for i, row := range rows {
		found[i] = Draft{
			ID: row.ID, TypeID: row.TypeID, InspectionType: api.InspectionType(row.InspectionType),
			Revision: row.Revision, UpdatedAt: row.UpdatedAt,
		}
	}
	return found, nil
}

// GetDraft returns one draft of an org.
func (s Store) GetDraft(ctx context.Context, orgID, id uuid.UUID) (Draft, error) {
	return getDraft(ctx, db.New(s.Pool), orgID, id)
}

func getDraft(ctx context.Context, q *db.Queries, orgID, id uuid.UUID) (Draft, error) {
	row, err := q.GetTemplateDraft(ctx, db.GetTemplateDraftParams{OrgID: orgID, ID: id})
	if err != nil {
		return Draft{}, notFound(err)
	}
	d := Draft{
		ID: row.ID, TypeID: row.TypeID, InspectionType: api.InspectionType(row.InspectionType),
		Revision: row.Revision, UpdatedAt: row.UpdatedAt,
	}
	return d, json.Unmarshal(row.Content, &d.Content)
}

// ListVersions returns up to limit versions of an org whose ID comes after the given one.
func (s Store) ListVersions(ctx context.Context, orgID uuid.UUID, f Filter, after uuid.UUID, limit int32) ([]Version, error) {
	rows, err := db.New(s.Pool).ListTemplateVersions(ctx, db.ListTemplateVersionsParams{
		OrgID: orgID, AfterID: after, TypeID: f.TypeID, InspectionType: (*string)(f.InspectionType), MaxRows: limit,
	})
	if err != nil {
		return nil, err
	}
	found := make([]Version, len(rows))
	for i, row := range rows {
		found[i] = Version{
			ID: row.ID, TypeID: row.TypeID, InspectionType: api.InspectionType(row.InspectionType),
			Number: row.Number, RuleSet: api.RuleSet(row.RuleSet), PublishedAt: row.PublishedAt,
		}
	}
	return found, nil
}

// GetVersion returns one version of an org.
func (s Store) GetVersion(ctx context.Context, orgID, id uuid.UUID) (Version, error) {
	return getVersion(ctx, db.New(s.Pool), orgID, id)
}

func getVersion(ctx context.Context, q *db.Queries, orgID, id uuid.UUID) (Version, error) {
	row, err := q.GetTemplateVersion(ctx, db.GetTemplateVersionParams{OrgID: orgID, ID: id})
	if err != nil {
		return Version{}, notFound(err)
	}
	v := Version{
		ID: row.ID, TypeID: row.TypeID, InspectionType: api.InspectionType(row.InspectionType),
		Number: row.Number, RuleSet: api.RuleSet(row.RuleSet), PublishedAt: row.PublishedAt,
	}
	return v, json.Unmarshal(row.Content, &v.Content)
}

// CreateDraft starts a draft in the actor's org. It copies the version named by from, or is
// empty if that is nil.
func (s Store) CreateDraft(ctx context.Context, actor access.Actor, typeID uuid.UUID, inspection api.InspectionType, from *uuid.UUID) (Draft, error) {
	if !inspection.Valid() {
		return Draft{}, users.InvalidError("there is no inspection type with this name")
	}
	id, err := uuid.NewV7()
	if err != nil {
		return Draft{}, err
	}
	d := Draft{ID: id, TypeID: typeID, InspectionType: inspection, Revision: 1, UpdatedAt: s.now(), Content: Content{Zones: []Zone{}}}
	return d, s.change(ctx, actor, func(tx pgx.Tx, q *db.Queries) error {
		if _, err := usedType(ctx, q, actor.OrgID, typeID, inspection); errors.Is(err, ErrNotFound) {
			return users.InvalidError("there is no vehicle type with this ID")
		} else if err != nil {
			return err
		}
		if from != nil {
			source, err := getVersion(ctx, q, actor.OrgID, *from)
			if errors.Is(err, ErrNotFound) || err == nil && source.TypeID != typeID {
				return users.InvalidError("this vehicle type has no template version with this ID")
			} else if err != nil {
				return err
			}
			d.Content = source.Content
		}
		content, err := json.Marshal(d.Content)
		if err != nil {
			return err
		}
		err = q.InsertTemplateDraft(ctx, db.InsertTemplateDraftParams{
			ID: id, OrgID: actor.OrgID, TypeID: typeID, InspectionType: string(inspection),
			Revision: d.Revision, Content: content, UpdatedAt: d.UpdatedAt,
		})
		if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok && pgErr.ConstraintName == "template_drafts_one_key" {
			return ErrDraftExists
		} else if err != nil {
			return err
		}
		return s.log(ctx, tx, actor, "template_draft", "created", id, nil, struct {
			TypeID         uuid.UUID          `json:"vehicle_type_id"`
			InspectionType api.InspectionType `json:"inspection_type"`
			From           *uuid.UUID         `json:"from_version_id"`
		}{typeID, inspection, from})
	})
}

// Starter names the starter template that a draft was made from.
type Starter struct {
	Name    string `json:"starter"`
	Version int    `json:"starter_version"`
}

// AddStarter saves c, which has no IDs yet, as a new draft of an org. It returns nil if the
// vehicle type does not have such inspections, or already has a draft or a version for them.
// A zone or component with the same name as one in another template of the vehicle type gets
// its ID, so that one tag serves both. The caller's transaction must hold the lock on the org.
func (s Store) AddStarter(ctx context.Context, tx pgx.Tx, orgID uuid.UUID, by audit.Actor, typeID uuid.UUID, inspection api.InspectionType, from Starter, c Content) (*Draft, error) {
	c, err := c.cleaned()
	if err != nil {
		return nil, err
	}
	q := db.New(tx)
	if _, err := usedType(ctx, q, orgID, typeID, inspection); errors.Is(err, ErrInspectionNotUsed) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	rows, err := q.TemplatesOfType(ctx, db.TemplatesOfTypeParams{OrgID: orgID, TypeID: typeID})
	if err != nil {
		return nil, err
	}
	others := make([]Content, len(rows))
	for i, row := range rows {
		if row.InspectionType == string(inspection) {
			return nil, nil
		}
		if err := json.Unmarshal(row.Content, &others[i]); err != nil {
			return nil, err
		}
	}
	c.takeIDs(others)
	if err := assignIDs(ctx, q, orgID, typeID, c); err != nil {
		return nil, err
	}

	id, err := uuid.NewV7()
	if err != nil {
		return nil, err
	}
	d := Draft{ID: id, TypeID: typeID, InspectionType: inspection, Revision: 1, UpdatedAt: s.now(), Content: c}
	content, err := json.Marshal(c)
	if err != nil {
		return nil, err
	}
	err = q.InsertTemplateDraft(ctx, db.InsertTemplateDraftParams{
		ID: id, OrgID: orgID, TypeID: typeID, InspectionType: string(inspection),
		Revision: d.Revision, Content: content, UpdatedAt: d.UpdatedAt,
	})
	if err != nil {
		return nil, err
	}
	return &d, s.logAs(ctx, tx, orgID, by, "template_draft", "created", id, nil, struct {
		TypeID         uuid.UUID          `json:"vehicle_type_id"`
		InspectionType api.InspectionType `json:"inspection_type"`
		Starter
	}{typeID, inspection, from})
}

// SaveDraft replaces the content of a draft in the actor's org and returns the result.
// Zones and components without an ID get one. The revision is the one the actor started
// from.
func (s Store) SaveDraft(ctx context.Context, actor access.Actor, id uuid.UUID, revision int, c Content) (Draft, error) {
	c, err := c.cleaned()
	if err != nil {
		return Draft{}, err
	}
	var d Draft
	err = s.change(ctx, actor, func(tx pgx.Tx, q *db.Queries) error {
		if d, err = openDraft(ctx, q, actor.OrgID, id, revision); err != nil {
			return err
		}
		if err := assignIDs(ctx, q, actor.OrgID, d.TypeID, c); err != nil {
			return err
		}
		before, err := json.Marshal(d.Content)
		if err != nil {
			return err
		}
		after, err := json.Marshal(c)
		if err != nil || bytes.Equal(before, after) {
			return err
		}
		d.Revision, d.UpdatedAt, d.Content = d.Revision+1, s.now(), c
		err = q.UpdateTemplateDraft(ctx, db.UpdateTemplateDraftParams{
			Revision: d.Revision, Content: after, UpdatedAt: d.UpdatedAt, OrgID: actor.OrgID, ID: id,
		})
		if err != nil {
			return err
		}
		// The published version keeps the content, so the log only says who changed it when.
		type audited struct {
			Revision int32 `json:"revision"`
		}
		return s.log(ctx, tx, actor, "template_draft", "updated", id, audited{d.Revision - 1}, audited{d.Revision})
	})
	return d, err
}

// CheckDraft checks a draft of an org against the current rule set of its vehicle type.
func (s Store) CheckDraft(ctx context.Context, orgID, id uuid.UUID) (Coverage, error) {
	q := db.New(s.Pool)
	d, err := getDraft(ctx, q, orgID, id)
	if err != nil {
		return Coverage{}, err
	}
	t, err := q.GetVehicleType(ctx, db.GetVehicleTypeParams{OrgID: orgID, ID: d.TypeID})
	if err != nil {
		return Coverage{}, err
	}
	return Check(api.RuleSet(t.RuleSet), d.InspectionType, d.Content), nil
}

// Publish turns a draft in the actor's org into the next version. It fails with an
// UncoveredError unless confirmed holds every uncovered item.
func (s Store) Publish(ctx context.Context, actor access.Actor, id uuid.UUID, revision int, confirmed []api.FmcsaItem) (Version, error) {
	versionID, err := uuid.NewV7()
	if err != nil {
		return Version{}, err
	}
	var v Version
	err = s.change(ctx, actor, func(tx pgx.Tx, q *db.Queries) error {
		d, err := openDraft(ctx, q, actor.OrgID, id, revision)
		if err != nil {
			return err
		}
		rules, err := usedType(ctx, q, actor.OrgID, d.TypeID, d.InspectionType)
		if err != nil {
			return err
		}
		if !d.Content.complete() {
			return ErrDraftIncomplete
		}
		if rules == api.RuleSetNone {
			d.Content = d.Content.withoutFMCSA()
		}
		uncovered := Check(rules, d.InspectionType, d.Content).Uncovered
		if slices.ContainsFunc(uncovered, func(item api.FmcsaItem) bool { return !slices.Contains(confirmed, item) }) {
			return UncoveredError(uncovered)
		}

		last, err := q.LastTemplateVersionNumber(ctx, db.LastTemplateVersionNumberParams{
			OrgID: actor.OrgID, TypeID: d.TypeID, InspectionType: string(d.InspectionType),
		})
		if err != nil {
			return err
		}
		v = Version{
			ID: versionID, TypeID: d.TypeID, InspectionType: d.InspectionType, Number: last + 1,
			RuleSet: rules, PublishedAt: s.now(), Content: d.Content,
		}
		content, err := json.Marshal(v.Content)
		if err != nil {
			return err
		}
		err = q.InsertTemplateVersion(ctx, db.InsertTemplateVersionParams{
			ID: v.ID, OrgID: actor.OrgID, TypeID: v.TypeID, InspectionType: string(v.InspectionType),
			Number: v.Number, RuleSet: string(v.RuleSet), Content: content, PublishedAt: v.PublishedAt,
		})
		if err != nil {
			return err
		}
		if err := q.DeleteTemplateDraft(ctx, db.DeleteTemplateDraftParams{OrgID: actor.OrgID, ID: id}); err != nil {
			return err
		}
		return s.log(ctx, tx, actor, "template_version", "published", v.ID, nil, struct {
			DraftID        uuid.UUID          `json:"draft_id"`
			TypeID         uuid.UUID          `json:"vehicle_type_id"`
			InspectionType api.InspectionType `json:"inspection_type"`
			Number         int32              `json:"number"`
			RuleSet        api.RuleSet        `json:"rule_set"`
			Uncovered      []api.FmcsaItem    `json:"confirmed_uncovered_items,omitempty"`
		}{id, v.TypeID, v.InspectionType, v.Number, v.RuleSet, uncovered})
	})
	return v, err
}

// openDraft returns a draft if the revision is still its latest.
func openDraft(ctx context.Context, q *db.Queries, orgID, id uuid.UUID, revision int) (Draft, error) {
	d, err := getDraft(ctx, q, orgID, id)
	if err != nil {
		return Draft{}, err
	}
	if int(d.Revision) != revision {
		return Draft{}, ErrDraftChanged
	}
	return d, nil
}

// usedType returns the rule set of a vehicle type that has the given inspections.
func usedType(ctx context.Context, q *db.Queries, orgID, id uuid.UUID, inspection api.InspectionType) (api.RuleSet, error) {
	t, err := q.GetVehicleType(ctx, db.GetVehicleTypeParams{OrgID: orgID, ID: id})
	if err != nil {
		return "", notFound(err)
	}
	if !slices.Contains(t.InspectionTypes, string(inspection)) {
		return "", ErrInspectionNotUsed
	}
	return api.RuleSet(t.RuleSet), nil
}

// assignIDs gives an ID to each zone and component of c that has none. It refuses IDs that
// the server did not create for this vehicle type.
func assignIDs(ctx context.Context, q *db.Queries, orgID, typeID uuid.UUID, c Content) error {
	var zones, components idSet
	for i := range c.Zones {
		zone := &c.Zones[i]
		if err := zones.add(&zone.ID); err != nil {
			return err
		}
		for j := range zone.Components {
			if err := components.add(&zone.Components[j].ID); err != nil {
				return err
			}
		}
	}
	known, err := q.CountZones(ctx, db.CountZonesParams{OrgID: orgID, TypeID: typeID, Ids: zones.old})
	if err != nil {
		return err
	}
	if int(known) != len(zones.old) {
		return users.InvalidError("a zone has an ID that does not belong to this vehicle type; leave the ID out for a new zone")
	}
	known, err = q.CountComponents(ctx, db.CountComponentsParams{OrgID: orgID, TypeID: typeID, Ids: components.old})
	if err != nil {
		return err
	}
	if int(known) != len(components.old) {
		return users.InvalidError("a component has an ID that does not belong to this vehicle type; leave the ID out for a new component")
	}
	if err := q.InsertZones(ctx, db.InsertZonesParams{Ids: zones.added, OrgID: orgID, TypeID: typeID}); err != nil {
		return err
	}
	return q.InsertComponents(ctx, db.InsertComponentsParams{Ids: components.added, OrgID: orgID, TypeID: typeID})
}

type idSet struct{ old, added []uuid.UUID }

// add notes the ID, after creating one if it is missing.
func (s *idSet) add(id *uuid.UUID) error {
	if *id != uuid.Nil {
		s.old = append(s.old, *id)
		return nil
	}
	var err error
	*id, err = uuid.NewV7()
	s.added = append(s.added, *id)
	return err
}

// change runs a change to the actor's templates. Changes to one org, including those to its
// vehicle types, happen one at a time, so what each one reads stays true until it is saved.
func (s Store) change(ctx context.Context, actor access.Actor, do func(pgx.Tx, *db.Queries) error) error {
	return pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		q := db.New(tx)
		if err := q.LockOrg(ctx, actor.OrgID); err != nil {
			return err
		}
		return do(tx, q)
	})
}

// log adds an audit entry for a change to one draft or version.
func (s Store) log(ctx context.Context, tx pgx.Tx, actor access.Actor, kind, verb string, id uuid.UUID, before, after any) error {
	return s.logAs(ctx, tx, actor.OrgID, audit.User(actor.UserID), kind, verb, id, before, after)
}

// logAs is log for a change that a command can make too.
func (s Store) logAs(ctx context.Context, tx pgx.Tx, orgID uuid.UUID, by audit.Actor, kind, verb string, id uuid.UUID, before, after any) error {
	return audit.Write(ctx, tx, audit.Entry{
		OrgID: orgID, Actor: by, Action: kind + "." + verb,
		Target: audit.Target{Kind: kind, ID: id}, At: s.Clock.Now(),
		Before: before, After: after,
	})
}

// now leaves out what Postgres does not store, so that a record reads the same later.
func (s Store) now() time.Time { return s.Clock.Now().Truncate(time.Microsecond) }

func notFound(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	return err
}
