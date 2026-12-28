// SPDX-License-Identifier: AGPL-3.0-or-later

package server

import (
	"context"
	"errors"
	"net/http"

	"github.com/google/uuid"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/access"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/inspections"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/users"
)

// ListInspections returns one page of the actor's org. The cursor is the last inspection's ID.
func (s *Server) ListInspections(ctx context.Context, req api.ListInspectionsRequestObject) (api.ListInspectionsResponseObject, error) {
	page, err := readPage(req.Params.Limit, req.Params.Cursor)
	if err != nil {
		return nil, err
	}
	p, actor := req.Params, actorFrom(ctx)
	if p.InspectionType != nil && !p.InspectionType.Valid() {
		return nil, invalid("there is no inspection type with this name")
	}
	filter := inspections.Filter{
		VehicleID: p.VehicleId, DriverID: p.DriverId, WalkaroundID: p.WalkaroundId,
		InspectionType: p.InspectionType, From: p.From, To: p.To,
	}
	if own := onlyOwn(actor); own != nil {
		if filter.DriverID != nil && *filter.DriverID != *own {
			return api.ListInspections200JSONResponse{Items: []api.InspectionSummary{}}, nil
		}
		filter.DriverID = own
	}
	found, err := s.inspections().List(ctx, actor.OrgID, filter, page.after, page.fetch())
	if err != nil {
		return nil, inspectionProblem(err)
	}
	found, next := cut(page, found, func(i inspections.Summary) string { return i.ID.String() })
	return api.ListInspections200JSONResponse{NextCursor: next, Items: each(found, func(i inspections.Summary) api.InspectionSummary {
		return api.InspectionSummary{
			Id: i.ID, WalkaroundId: i.WalkaroundID, VehicleId: i.VehicleID, DriverId: i.DriverID, TemplateVersionId: i.TemplateVersionID,
			InspectionType: api.InspectionType(i.InspectionType), CompletedAt: i.CompletedAt.UTC(), ReceivedAt: i.ReceivedAt.UTC(),
		}
	})}, nil
}

// ListInspectionLog returns one page of the submitted and missed inspections of the actor's org.
// The cursor is the last entry's ID.
func (s *Server) ListInspectionLog(ctx context.Context, req api.ListInspectionLogRequestObject) (api.ListInspectionLogResponseObject, error) {
	p := req.Params
	page, err := readPage(p.Limit, p.Cursor)
	if err != nil {
		return nil, err
	}
	switch {
	case p.InspectionType != nil && !p.InspectionType.Valid():
		return nil, invalid("there is no inspection type with this name")
	case p.Result != nil && !p.Result.Valid():
		return nil, invalid("there is no result with this name")
	case p.VerificationLevel != nil && !p.VerificationLevel.Valid():
		return nil, invalid("there is no verification level with this name")
	}
	filter := inspections.LogFilter{
		SiteID: p.SiteId, VehicleID: p.VehicleId, DriverID: p.DriverId,
		InspectionType: p.InspectionType, Result: p.Result, Level: p.VerificationLevel,
		OnlyLate: p.Late != nil && *p.Late,
	}
	if p.FromDay != nil {
		filter.FromDay = &p.FromDay.Time
	}
	if p.ToDay != nil {
		filter.ToDay = &p.ToDay.Time
	}
	found, err := s.inspections().Log(ctx, actorFrom(ctx).OrgID, filter, page.after, page.fetch())
	if err != nil {
		return nil, inspectionProblem(err)
	}
	found, next := cut(page, found, func(e inspections.LogEntry) string { return e.ID.String() })
	return api.ListInspectionLog200JSONResponse{NextCursor: next, Items: each(found, func(e inspections.LogEntry) api.InspectionLogEntry {
		return api.InspectionLogEntry{
			Id: e.ID, VehicleId: e.VehicleID, SiteId: e.SiteID, InspectionType: api.InspectionType(e.Type), At: e.At.UTC(),
			TimeZone: e.TimeZone, Result: e.Result, Late: e.Late, DriverId: e.DriverID, VerificationLevel: e.Level,
		}
	})}, nil
}

// GetInspection returns one inspection of the actor's org.
func (s *Server) GetInspection(ctx context.Context, req api.GetInspectionRequestObject) (api.GetInspectionResponseObject, error) {
	actor := actorFrom(ctx)
	found, err := s.inspections().Get(ctx, actor.OrgID, onlyOwn(actor), req.InspectionId)
	if err != nil {
		return nil, inspectionProblem(err)
	}
	return api.GetInspection200JSONResponse(apiInspection(found)), nil
}

// SubmitInspection saves a finished inspection in the actor's org.
func (s *Server) SubmitInspection(ctx context.Context, req api.SubmitInspectionRequestObject) (api.SubmitInspectionResponseObject, error) {
	if req.Body.Record.Id != req.InspectionId {
		return nil, invalid("the record has another ID than the address")
	}
	saved, err := s.inspections().Submit(ctx, actorFrom(ctx), req.Body.Record, req.Body.PhoneTimeAtSync)
	if missing, ok := errors.AsType[inspections.UnfinishedError](err); ok {
		detail := "Nothing was saved. The inspection still needs everything listed in missing."
		return api.SubmitInspection422ApplicationProblemPlusJSONResponse{
			Status: http.StatusUnprocessableEntity, Code: "inspection_unfinished", Title: "Inspection is not finished",
			Detail: &detail, Missing: missing,
		}, nil
	}
	if err != nil {
		return nil, inspectionProblem(err)
	}
	return api.SubmitInspection200JSONResponse(apiInspection(saved)), nil
}

// AmendInspection adds a correction to an inspection in the actor's org.
func (s *Server) AmendInspection(ctx context.Context, req api.AmendInspectionRequestObject) (api.AmendInspectionResponseObject, error) {
	actor := actorFrom(ctx)
	added, err := s.inspections().Amend(ctx, actor, onlyOwn(actor), req.InspectionId, req.Body.Text)
	if err != nil {
		return nil, inspectionProblem(err)
	}
	return api.AmendInspection201JSONResponse(apiAmendment(added)), nil
}

func (s *Server) inspections() inspections.Store {
	return inspections.Store{Pool: s.Pool, Clock: s.Clock, TagKeys: s.TagKeys, Logger: s.Logger}
}

// onlyOwn returns the actor's ID if they may see only the inspections that they signed, or nil
// if they may see all.
func onlyOwn(actor access.Actor) *uuid.UUID {
	if managers.Allows(actor) {
		return nil
	}
	return &actor.UserID
}

func apiInspection(i inspections.Inspection) api.Inspection {
	return api.Inspection{
		Record: i.Record, RecordSha256: i.RecordSHA256, InspectionType: i.InspectionType,
		PhoneTimeAtSync: i.PhoneTime.UTC(), ReceivedAt: i.ReceivedAt.UTC(), CompletedAt: i.CompletedAt.UTC(), TimeZone: i.TimeZone,
		VerificationLevel: i.Level, Verdicts: i.Verdicts, UnscannedZoneIds: i.Unscanned, Amendments: each(i.Amendments, apiAmendment),
	}
}

func apiAmendment(a inspections.Amendment) api.Amendment {
	return api.Amendment{Id: a.ID, AuthorId: a.AuthorID, CreatedAt: a.CreatedAt.UTC(), Text: a.Text}
}

// inspectionProblem turns the errors that a client can act on into problems.
func inspectionProblem(err error) error {
	if e, ok := errors.AsType[users.InvalidError](err); ok {
		return invalid(e.Error())
	}
	conflict := func(code, title string) error {
		return &problemError{status: http.StatusConflict, code: code, title: title, detail: err.Error()}
	}
	switch {
	case errors.Is(err, inspections.ErrNotFound), errors.Is(err, inspections.ErrVehicleNotFound), errors.Is(err, inspections.ErrTemplateNotFound):
		return &problemError{status: http.StatusNotFound, code: "not_found", title: "Not found", detail: err.Error()}
	case errors.Is(err, inspections.ErrNotSigner):
		return &problemError{status: http.StatusForbidden, code: "not_signer", title: "Signed by someone else", detail: err.Error()}
	case errors.Is(err, inspections.ErrReviewDiffers):
		return conflict("review_differs", "Review already submitted")
	case errors.Is(err, inspections.ErrDiffers):
		return conflict("inspection_differs", "Inspection already submitted")
	case errors.Is(err, inspections.ErrWalkaroundTaken):
		return conflict("walkaround_taken", "Walkaround belongs to another driver")
	case errors.Is(err, inspections.ErrVehicleInspected):
		return conflict("vehicle_already_inspected", "Vehicle already inspected")
	case errors.Is(err, inspections.ErrIDInUse):
		return conflict("id_in_use", "ID already in use")
	}
	return err
}
