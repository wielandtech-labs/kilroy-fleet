// SPDX-License-Identifier: AGPL-3.0-or-later

package server

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/audit"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/db"
)

// ListAuditEntries returns one page of the audit log of the actor's org. The cursor is the last
// entry's ID.
func (s *Server) ListAuditEntries(ctx context.Context, req api.ListAuditEntriesRequestObject) (api.ListAuditEntriesResponseObject, error) {
	p := req.Params
	page, err := readPage(p.Limit, p.Cursor)
	if err != nil {
		return nil, err
	}
	switch {
	case p.ActorKind != nil && !p.ActorKind.Valid():
		return nil, invalid("there is no kind of actor with this name")
	case p.Action != nil && !p.Action.Valid():
		return nil, invalid("there is no action with this name")
	}
	found, err := audit.List(ctx, db.New(s.Pool), actorFrom(ctx).OrgID, audit.Filter{
		From: p.From, Until: p.Until, ActorID: p.ActorId, ActorKind: p.ActorKind, Action: p.Action, TargetID: p.RecordId,
	}, page.after, page.fetch())
	if errors.Is(err, audit.ErrUnknownCursor) {
		return nil, invalid("the cursor does not belong to this list; start again from the first page")
	} else if err != nil {
		return nil, err
	}
	found, next := cut(page, found, func(e db.ListAuditEntriesRow) string { return e.ID.String() })
	return api.ListAuditEntries200JSONResponse{NextCursor: next, Items: each(found, func(e db.ListAuditEntriesRow) api.AuditEntry {
		return api.AuditEntry{
			Id: e.ID, At: e.At.UTC(), ActorKind: api.AuditActorKind(e.ActorKind), ActorId: e.ActorID, Action: api.AuditAction(e.Action),
			RecordKind: api.AuditRecordKind(e.TargetKind), RecordId: e.TargetID, VehicleId: e.VehicleID,
			Before: auditedValues(e.Before), After: auditedValues(e.After),
		}
	})}, nil
}

func auditedValues(stored []byte) *json.RawMessage {
	if stored == nil {
		return nil
	}
	return new(json.RawMessage(stored))
}
