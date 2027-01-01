// SPDX-License-Identifier: AGPL-3.0-or-later

package audit

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/db"
)

// ErrUnknownCursor means that a page should start after an entry that the org does not have.
var ErrUnknownCursor = errors.New("the org has no such audit entry")

// Filter limits a list of entries. Nil lets everything through.
type Filter struct {
	From, Until *time.Time // From is included, Until is not
	ActorID     *uuid.UUID
	ActorKind   *api.AuditActorKind
	Action      *api.AuditAction
	TargetID    *uuid.UUID
}

// List returns up to limit entries of an org, the latest first. It starts after the entry with
// the given ID, unless that is zero.
func List(ctx context.Context, q *db.Queries, orgID uuid.UUID, f Filter, after uuid.UUID, limit int32) ([]db.ListAuditEntriesRow, error) {
	params := db.ListAuditEntriesParams{
		OrgID: orgID, FromTime: f.From, UntilTime: f.Until, ActorID: f.ActorID, ActorKind: (*string)(f.ActorKind),
		Action: (*string)(f.Action), TargetID: f.TargetID, MaxRows: limit,
	}
	if after != uuid.Nil {
		at, err := q.GetAuditEntryTime(ctx, db.GetAuditEntryTimeParams{OrgID: orgID, ID: after})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrUnknownCursor
		} else if err != nil {
			return nil, err
		}
		params.BeforeTime, params.BeforeID = &at, &after
	}
	return q.ListAuditEntries(ctx, params)
}
