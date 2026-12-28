// SPDX-License-Identifier: AGPL-3.0-or-later

package server

import (
	"context"
	"time"

	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/schedules"
)

// ListExpectedInspections returns one page of the actor's org. The cursor is the last record's
// ID.
func (s *Server) ListExpectedInspections(ctx context.Context, req api.ListExpectedInspectionsRequestObject) (api.ListExpectedInspectionsResponseObject, error) {
	p := req.Params
	page, err := readPage(p.Limit, p.Cursor)
	if err != nil {
		return nil, err
	}
	if p.Status != nil && !p.Status.Valid() {
		return nil, invalid("there is no status with this name")
	}
	filter := schedules.ExpectedFilter{SiteID: p.SiteId, VehicleID: p.VehicleId, Status: p.Status}
	if p.Day != nil {
		filter.Day = &p.Day.Time
	}
	found, err := s.schedules().ListExpected(ctx, actorFrom(ctx).OrgID, filter, page.after, page.fetch())
	if err != nil {
		return nil, err
	}
	found, next := cut(page, found, func(e schedules.Expected) string { return e.ID.String() })
	return api.ListExpectedInspections200JSONResponse{Items: each(found, apiExpected), NextCursor: next}, nil
}

// GetExpectedInspection returns one expected inspection of the actor's org with its history.
func (s *Server) GetExpectedInspection(ctx context.Context, req api.GetExpectedInspectionRequestObject) (api.GetExpectedInspectionResponseObject, error) {
	found, changes, err := s.schedules().GetExpected(ctx, actorFrom(ctx).OrgID, req.ExpectedInspectionId)
	if err != nil {
		return nil, scheduleProblem(err)
	}
	return api.GetExpectedInspection200JSONResponse(apiExpectedDetail(found, changes)), nil
}

// ExcuseExpectedInspection lets a vehicle in the actor's org off an inspection.
func (s *Server) ExcuseExpectedInspection(ctx context.Context, req api.ExcuseExpectedInspectionRequestObject) (api.ExcuseExpectedInspectionResponseObject, error) {
	excused, changes, err := s.schedules().Excuse(ctx, actorFrom(ctx), req.ExpectedInspectionId, req.Body.Reason)
	if err != nil {
		return nil, scheduleProblem(err)
	}
	return api.ExcuseExpectedInspection200JSONResponse(apiExpectedDetail(excused, changes)), nil
}

// UndoExpectedInspectionExcuse takes back an excuse in the actor's org.
func (s *Server) UndoExpectedInspectionExcuse(ctx context.Context, req api.UndoExpectedInspectionExcuseRequestObject) (api.UndoExpectedInspectionExcuseResponseObject, error) {
	if err := s.schedules().UndoExcuse(ctx, actorFrom(ctx), req.ExpectedInspectionId); err != nil {
		return nil, scheduleProblem(err)
	}
	return api.UndoExpectedInspectionExcuse204Response{}, nil
}

func apiExpected(e schedules.Expected) api.ExpectedInspection {
	out := api.ExpectedInspection{
		Id: e.ID, VehicleId: e.VehicleID, SiteId: e.SiteID, InspectionType: api.InspectionType(e.InspectionType),
		Day: openapi_types.Date{Time: e.Day}, TimeZone: e.TimeZone, DeadlineAt: e.DeadlineAt.UTC(), GraceEndsAt: e.GraceEndsAt.UTC(),
		Status: api.ExpectedStatus(e.Status),
	}
	if e.InspectionID != nil && e.CompletedAt != nil && e.ReceivedAt != nil {
		out.Inspection = &api.MatchedInspection{
			Id: *e.InspectionID, CompletedAt: e.CompletedAt.UTC(), ReceivedAt: e.ReceivedAt.UTC(),
			SyncDelaySeconds: int64(e.ReceivedAt.Sub(*e.CompletedAt) / time.Second),
		}
	}
	return out
}

func apiExpectedDetail(e schedules.Expected, changes []schedules.Change) api.ExpectedInspectionDetail {
	return api.ExpectedInspectionDetail{
		ExpectedInspection: apiExpected(e),
		Changes: each(changes, func(c schedules.Change) api.ExpectedInspectionChange {
			return api.ExpectedInspectionChange{
				Number: int(c.Number), From: api.ExpectedStatus(c.FromStatus), To: api.ExpectedStatus(c.ToStatus),
				Cause: api.ExpectedChangeCause(c.Cause), InspectionId: c.InspectionID, ActorId: c.ActorID, Reason: c.Reason, At: c.ChangedAt.UTC(),
			}
		}),
	}
}
