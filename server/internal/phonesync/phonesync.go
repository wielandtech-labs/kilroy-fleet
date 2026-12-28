// SPDX-License-Identifier: AGPL-3.0-or-later

// Package phonesync tells the driver app what changed since it last asked, so that it can
// inspect vehicles without a connection.
package phonesync

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/db"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/fleet"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/inspections"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/templates"
)

// pageSize is how many records one answer covers. A phone with a slow connection has to
// receive a whole page before its request times out.
const pageSize = 500

// Page holds the records behind some changes, as they are now.
type Page struct {
	Reset     bool // starts from the beginning
	Cursor    string
	More      bool
	Sites     []fleet.Site
	Types     []fleet.Type
	Vehicles  []Vehicle
	Templates []templates.Version
	Tags      []Tag
	Removed   []uuid.UUID // changed records that phones should not keep
}

// Vehicle is a vehicle with the reasons for its status.
type Vehicle struct {
	fleet.Vehicle
	PendingDefects []db.SyncPendingDefectsRow // safety defects first
	Review         inspections.VehicleReview
}

// Tag is a tag and the zone that it is in.
type Tag struct {
	ID, VehicleID, ZoneID uuid.UUID
	PublicID              string
}

// Store reads changes.
type Store struct {
	Pool *pgxpool.Pool
}

// Read returns the next changes of an org after a cursor. It starts from the beginning if
// the cursor is empty, has another epoch, or is ahead of the org.
func (s Store) Read(ctx context.Context, orgID uuid.UUID, cursor string) (Page, error) {
	var page Page
	// One view of the database for all queries.
	options := pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}
	err := pgx.BeginTxFunc(ctx, s.Pool, options, func(tx pgx.Tx) error {
		q := db.New(tx)
		now, err := q.GetSyncPosition(ctx, orgID)
		if err != nil {
			return err
		}
		after, ok := parseCursor(cursor, now.SyncEpoch)
		if !ok || after > now.Revision {
			page.Reset, after = true, 0
		}
		changes, err := q.ListSyncChanges(ctx, db.ListSyncChangesParams{OrgID: orgID, After: after, MaxRows: pageSize})
		if err != nil {
			return err
		}
		if len(changes) > 0 {
			after = changes[len(changes)-1].Revision
		}
		page.Cursor, page.More = formatCursor(now.SyncEpoch, after), after < now.Revision
		return page.fill(ctx, q, orgID, changes)
	})
	return page, err
}

// fill reads the changed records. Those that are not found are the ones to remove.
func (p *Page) fill(ctx context.Context, q *db.Queries, orgID uuid.UUID, changes []db.ListSyncChangesRow) error {
	ids := map[string][]uuid.UUID{}
	for _, c := range changes {
		ids[c.Kind] = append(ids[c.Kind], c.RecordID)
	}
	found := make(map[uuid.UUID]bool, len(changes))

	sites, err := q.SyncSites(ctx, db.SyncSitesParams{OrgID: orgID, Ids: ids["site"]})
	if err != nil {
		return err
	}
	for _, row := range sites {
		found[row.ID] = true
		p.Sites = append(p.Sites, fleet.Site(row))
	}

	types, err := q.SyncVehicleTypes(ctx, db.SyncVehicleTypesParams{OrgID: orgID, Ids: ids["vehicle_type"]})
	if err != nil {
		return err
	}
	for _, row := range types {
		found[row.ID] = true
		p.Types = append(p.Types, fleet.Type(row))
	}

	vehicles, err := q.SyncVehicles(ctx, db.SyncVehiclesParams{OrgID: orgID, Ids: ids["vehicle"]})
	if err != nil {
		return err
	}
	rows, err := q.SyncPendingDefects(ctx, db.SyncPendingDefectsParams{OrgID: orgID, VehicleIds: ids["vehicle"]})
	if err != nil {
		return err
	}
	pending := map[uuid.UUID][]db.SyncPendingDefectsRow{}
	for _, row := range rows {
		pending[row.VehicleID] = append(pending[row.VehicleID], row)
	}
	reviews, err := inspections.Reviews(ctx, q, orgID, ids["vehicle"]...)
	if err != nil {
		return err
	}
	for _, row := range vehicles {
		found[row.ID] = true
		p.Vehicles = append(p.Vehicles, Vehicle{fleet.VehicleFrom(db.GetVehicleRow(row)), pending[row.ID], reviews[row.ID]})
	}

	versions, err := q.SyncTemplateVersions(ctx, db.SyncTemplateVersionsParams{OrgID: orgID, Ids: ids["template_version"]})
	if err != nil {
		return err
	}
	for _, row := range versions {
		found[row.ID] = true
		v := templates.Version{
			ID: row.ID, TypeID: row.TypeID, InspectionType: api.InspectionType(row.InspectionType),
			Number: row.Number, RuleSet: api.RuleSet(row.RuleSet), PublishedAt: row.PublishedAt,
		}
		if err := json.Unmarshal(row.Content, &v.Content); err != nil {
			return err
		}
		p.Templates = append(p.Templates, v)
	}

	// Two queries, because Postgres can choose a very slow plan for a join of them right after
	// many tags were added.
	tags, err := q.GetTags(ctx, db.GetTagsParams{OrgID: orgID, Ids: ids["tag"]})
	if err != nil {
		return err
	}
	publicIDs := make(map[uuid.UUID]string, len(tags))
	for _, row := range tags {
		publicIDs[row.ID] = row.PublicID
	}
	places, err := q.OpenTagAssignments(ctx, db.OpenTagAssignmentsParams{OrgID: orgID, TagIds: ids["tag"]})
	if err != nil {
		return err
	}
	for _, row := range places {
		found[row.TagID] = true
		p.Tags = append(p.Tags, Tag{ID: row.TagID, VehicleID: row.VehicleID, ZoneID: row.ZoneID, PublicID: publicIDs[row.TagID]})
	}

	for _, c := range changes {
		if !found[c.RecordID] {
			p.Removed = append(p.Removed, c.RecordID)
		}
	}
	return nil
}

// Each org has its own epoch, so a cursor from another org or an earlier installation of the
// server is never mistaken for one of this org.
func formatCursor(epoch uuid.UUID, revision int64) string {
	return epoch.String() + "." + strconv.FormatInt(revision, 10)
}

func parseCursor(cursor string, epoch uuid.UUID) (revision int64, ok bool) {
	name, number, _ := strings.Cut(cursor, ".")
	revision, err := strconv.ParseInt(number, 10, 64)
	return revision, err == nil && revision >= 0 && name == epoch.String()
}
