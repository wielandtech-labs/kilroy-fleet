// SPDX-License-Identifier: AGPL-3.0-or-later

package server

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"
	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/retention"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/users"
)

// GetRetention returns how long the actor's org keeps its records.
func (s *Server) GetRetention(ctx context.Context, _ api.GetRetentionRequestObject) (api.GetRetentionResponseObject, error) {
	found, err := s.retention().Get(ctx, actorFrom(ctx).OrgID)
	if err != nil {
		return nil, err
	}
	return api.GetRetention200JSONResponse(apiRetention(found)), nil
}

// SaveRetention changes how long the actor's org keeps its records.
func (s *Server) SaveRetention(ctx context.Context, req api.SaveRetentionRequestObject) (api.SaveRetentionResponseObject, error) {
	saved, err := s.retention().Save(ctx, actorFrom(ctx), req.Body.KeepMonths, req.Body.Confirmed)
	if err != nil {
		return nil, retentionProblem(err)
	}
	return api.SaveRetention200JSONResponse(apiRetention(saved)), nil
}

// ResumeRemoval ends the pause in removal after a restore, for the actor's org.
func (s *Server) ResumeRemoval(ctx context.Context, req api.ResumeRemovalRequestObject) (api.ResumeRemovalResponseObject, error) {
	resumed, err := s.retention().Resume(ctx, actorFrom(ctx), req.Body.Confirmed)
	if err != nil {
		return nil, retentionProblem(err)
	}
	return api.ResumeRemoval200JSONResponse(apiRetention(resumed)), nil
}

// PreviewRetention counts what another setting would remove from the actor's org.
func (s *Server) PreviewRetention(ctx context.Context, req api.PreviewRetentionRequestObject) (api.PreviewRetentionResponseObject, error) {
	counts, err := s.retention().Preview(ctx, actorFrom(ctx).OrgID, req.Params.KeepMonths)
	if err != nil {
		return nil, retentionProblem(err)
	}
	return api.PreviewRetention200JSONResponse(counts), nil
}

// ListLegalHolds returns one page of the actor's org, the latest first. The cursor is the last
// legal hold's ID.
func (s *Server) ListLegalHolds(ctx context.Context, req api.ListLegalHoldsRequestObject) (api.ListLegalHoldsResponseObject, error) {
	page, err := readPage(req.Params.Limit, req.Params.Cursor)
	if err != nil {
		return nil, err
	}
	var before *uuid.UUID
	if req.Params.Cursor != nil {
		before = &page.after
	}
	found, err := s.retention().ListHolds(ctx, actorFrom(ctx).OrgID, before, page.fetch())
	if err != nil {
		return nil, err
	}
	found, next := cut(page, found, func(h retention.LegalHold) string { return h.ID.String() })
	return api.ListLegalHolds200JSONResponse{Items: each(found, apiLegalHold), NextCursor: next}, nil
}

// PlaceLegalHold keeps records of the actor's org from being removed.
func (s *Server) PlaceLegalHold(ctx context.Context, req api.PlaceLegalHoldRequestObject) (api.PlaceLegalHoldResponseObject, error) {
	day := func(d *openapi_types.Date) *time.Time {
		if d == nil {
			return nil
		}
		return &d.Time
	}
	scope := retention.Scope{VehicleID: req.Body.VehicleId, FromDay: day(req.Body.FromDay), ToDay: day(req.Body.ToDay)}
	placed, err := s.retention().PlaceHold(ctx, actorFrom(ctx), scope, req.Body.Reason)
	if err != nil {
		return nil, retentionProblem(err)
	}
	return api.PlaceLegalHold201JSONResponse(apiLegalHold(placed)), nil
}

// ReleaseLegalHold ends a legal hold of the actor's org.
func (s *Server) ReleaseLegalHold(ctx context.Context, req api.ReleaseLegalHoldRequestObject) (api.ReleaseLegalHoldResponseObject, error) {
	released, err := s.retention().ReleaseHold(ctx, actorFrom(ctx), req.LegalHoldId, req.Body.Reason)
	if err != nil {
		return nil, retentionProblem(err)
	}
	return api.ReleaseLegalHold200JSONResponse(apiLegalHold(released)), nil
}

func (s *Server) retention() retention.Store {
	return retention.Store{Pool: s.Pool, Clock: s.Clock, Photos: s.photos()}
}

func apiRetention(r retention.Setting) api.Retention {
	out := api.Retention{NextRemoval: r.Next}
	if r.KeepMonths != nil {
		out.KeepMonths = new(int(*r.KeepMonths))
	}
	if r.RestoredBackupAt != nil {
		out.RestoredBackupAt = new(r.RestoredBackupAt.UTC())
	}
	return out
}

func apiLegalHold(h retention.LegalHold) api.LegalHold {
	day := func(d *time.Time) *openapi_types.Date {
		if d == nil {
			return nil
		}
		return &openapi_types.Date{Time: *d}
	}
	out := api.LegalHold{
		Id: h.ID, VehicleId: h.VehicleID, FromDay: day(h.FromDay), ToDay: day(h.ToDay), Reason: h.Reason,
		PlacedBy: h.PlacedBy, PlacedAt: h.PlacedAt.UTC(), ReleasedBy: h.ReleasedBy, ReleaseReason: h.ReleaseReason,
	}
	if h.ReleasedAt != nil {
		out.ReleasedAt = new(h.ReleasedAt.UTC())
	}
	return out
}

// retentionProblem turns the errors that a client can act on into problems.
func retentionProblem(err error) error {
	if e, ok := errors.AsType[users.InvalidError](err); ok {
		return invalid(e.Error())
	}
	switch {
	case errors.Is(err, retention.ErrNotFound):
		return &problemError{status: http.StatusNotFound, code: "not_found", title: "Not found"}
	case errors.Is(err, retention.ErrReleased):
		return &problemError{status: http.StatusConflict, code: "hold_released", title: "Hold released", detail: err.Error()}
	case errors.Is(err, retention.ErrNotConfirmed):
		return &problemError{status: http.StatusConflict, code: "removal_not_confirmed", title: "Removal not confirmed", detail: err.Error()}
	}
	return err
}
