// SPDX-License-Identifier: AGPL-3.0-or-later

package server

import (
	"bytes"
	"context"
	"errors"
	"net/http"

	"github.com/google/uuid"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/fleet"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/users"
)

// ListSites returns one page of the actor's org. The cursor is the last site's ID.
func (s *Server) ListSites(ctx context.Context, req api.ListSitesRequestObject) (api.ListSitesResponseObject, error) {
	page, err := readPage(req.Params.Limit, req.Params.Cursor)
	if err != nil {
		return nil, err
	}
	found, err := s.fleet().ListSites(ctx, actorFrom(ctx).OrgID, page.after, page.fetch())
	if err != nil {
		return nil, err
	}
	found, next := cut(page, found, func(site fleet.Site) string { return site.ID.String() })
	return api.ListSites200JSONResponse{Items: each(found, apiSite), NextCursor: next}, nil
}

// CreateSite adds a site to the actor's org.
func (s *Server) CreateSite(ctx context.Context, req api.CreateSiteRequestObject) (api.CreateSiteResponseObject, error) {
	site, err := s.fleet().CreateSite(ctx, actorFrom(ctx), req.Body.Name, req.Body.TimeZone)
	if err != nil {
		return nil, fleetProblem(err)
	}
	return api.CreateSite201JSONResponse(apiSite(site)), nil
}

// UpdateSite edits, retires or reactivates a site in the actor's org.
func (s *Server) UpdateSite(ctx context.Context, req api.UpdateSiteRequestObject) (api.UpdateSiteResponseObject, error) {
	site, err := s.fleet().UpdateSite(ctx, actorFrom(ctx), req.SiteId, fleet.SiteChanges{
		Name: req.Body.Name, TimeZone: req.Body.TimeZone, Status: req.Body.Status,
	})
	if count, ok := errors.AsType[fleet.SiteInUseError](err); ok {
		detail, vehicles := err.Error(), int(count)
		return api.UpdateSite409ApplicationProblemPlusJSONResponse{
			Status: http.StatusConflict, Code: "site_in_use", Title: "Site in use", Detail: &detail, ActiveVehicles: &vehicles,
		}, nil
	}
	if err != nil {
		return nil, fleetProblem(err)
	}
	return api.UpdateSite200JSONResponse(apiSite(site)), nil
}

// ListVehicleTypes returns one page of the actor's org. The cursor is the last type's ID.
func (s *Server) ListVehicleTypes(ctx context.Context, req api.ListVehicleTypesRequestObject) (api.ListVehicleTypesResponseObject, error) {
	page, err := readPage(req.Params.Limit, req.Params.Cursor)
	if err != nil {
		return nil, err
	}
	found, err := s.fleet().ListTypes(ctx, actorFrom(ctx).OrgID, page.after, page.fetch())
	if err != nil {
		return nil, err
	}
	found, next := cut(page, found, func(t fleet.Type) string { return t.ID.String() })
	return api.ListVehicleTypes200JSONResponse{Items: each(found, apiVehicleType), NextCursor: next}, nil
}

// CreateVehicleType adds a vehicle type to the actor's org.
func (s *Server) CreateVehicleType(ctx context.Context, req api.CreateVehicleTypeRequestObject) (api.CreateVehicleTypeResponseObject, error) {
	t, err := s.fleet().CreateType(ctx, actorFrom(ctx), *req.Body)
	if err != nil {
		return nil, fleetProblem(err)
	}
	return api.CreateVehicleType201JSONResponse(apiVehicleType(t)), nil
}

// UpdateVehicleType edits a vehicle type in the actor's org.
func (s *Server) UpdateVehicleType(ctx context.Context, req api.UpdateVehicleTypeRequestObject) (api.UpdateVehicleTypeResponseObject, error) {
	t, err := s.fleet().UpdateType(ctx, actorFrom(ctx), req.VehicleTypeId, fleet.TypeChanges{
		Name: req.Body.Name, InspectionTypes: req.Body.InspectionTypes, RuleSet: req.Body.RuleSet,
		CanTow: req.Body.CanTow, CanBeTowed: req.Body.CanBeTowed,
	})
	if err != nil {
		return nil, fleetProblem(err)
	}
	return api.UpdateVehicleType200JSONResponse(apiVehicleType(t)), nil
}

// ListVehicles returns one page of the actor's org. The cursor is the last vehicle's ID.
func (s *Server) ListVehicles(ctx context.Context, req api.ListVehiclesRequestObject) (api.ListVehiclesResponseObject, error) {
	page, err := readPage(req.Params.Limit, req.Params.Cursor)
	if err != nil {
		return nil, err
	}
	found, err := s.fleet().ListVehicles(ctx, actorFrom(ctx).OrgID, page.after, page.fetch())
	if err != nil {
		return nil, err
	}
	found, next := cut(page, found, func(v fleet.Vehicle) string { return v.ID.String() })
	return api.ListVehicles200JSONResponse{Items: each(found, apiVehicle), NextCursor: next}, nil
}

// GetVehicle returns one vehicle of the actor's org.
func (s *Server) GetVehicle(ctx context.Context, req api.GetVehicleRequestObject) (api.GetVehicleResponseObject, error) {
	v, err := s.fleet().GetVehicle(ctx, actorFrom(ctx).OrgID, req.VehicleId)
	if err != nil {
		return nil, fleetProblem(err)
	}
	return api.GetVehicle200JSONResponse(apiVehicle(v)), nil
}

// CreateVehicle adds a vehicle to the actor's org.
func (s *Server) CreateVehicle(ctx context.Context, req api.CreateVehicleRequestObject) (api.CreateVehicleResponseObject, error) {
	v, err := s.fleet().CreateVehicle(ctx, actorFrom(ctx), fleet.Vehicle{
		UnitNumber: req.Body.UnitNumber, TypeID: req.Body.TypeId, SiteID: req.Body.SiteId,
		VIN: orEmpty(req.Body.Vin), SerialNumber: orEmpty(req.Body.SerialNumber), Plate: orEmpty(req.Body.Plate),
		MeterUnit: string(req.Body.MeterUnit),
	})
	if err != nil {
		return nil, fleetProblem(err)
	}
	return api.CreateVehicle201JSONResponse(apiVehicle(v)), nil
}

// UpdateVehicle edits, retires or reactivates a vehicle in the actor's org.
func (s *Server) UpdateVehicle(ctx context.Context, req api.UpdateVehicleRequestObject) (api.UpdateVehicleResponseObject, error) {
	v, err := s.fleet().UpdateVehicle(ctx, actorFrom(ctx), req.VehicleId, fleet.VehicleChanges{
		UnitNumber: req.Body.UnitNumber, TypeID: req.Body.TypeId, SiteID: req.Body.SiteId,
		VIN: req.Body.Vin, SerialNumber: req.Body.SerialNumber, Plate: req.Body.Plate,
		MeterUnit: req.Body.MeterUnit, Status: req.Body.Status,
	})
	if err != nil {
		return nil, fleetProblem(err)
	}
	return api.UpdateVehicle200JSONResponse(apiVehicle(v)), nil
}

// ListVehicleHolds returns one page of a vehicle in the actor's org. The cursor is the last hold's
// ID.
func (s *Server) ListVehicleHolds(ctx context.Context, req api.ListVehicleHoldsRequestObject) (api.ListVehicleHoldsResponseObject, error) {
	page, err := readPage(req.Params.Limit, req.Params.Cursor)
	if err != nil {
		return nil, err
	}
	var before *uuid.UUID
	if req.Params.Cursor != nil {
		before = &page.after
	}
	found, err := s.fleet().ListHolds(ctx, actorFrom(ctx).OrgID, req.VehicleId, before, page.fetch())
	if err != nil {
		return nil, fleetProblem(err)
	}
	found, next := cut(page, found, func(h fleet.Hold) string { return h.ID.String() })
	return api.ListVehicleHolds200JSONResponse{Items: each(found, apiHold), NextCursor: next}, nil
}

// PlaceVehicleHold takes a vehicle in the actor's org out of service.
func (s *Server) PlaceVehicleHold(ctx context.Context, req api.PlaceVehicleHoldRequestObject) (api.PlaceVehicleHoldResponseObject, error) {
	placed, err := s.fleet().PlaceHold(ctx, actorFrom(ctx), req.VehicleId, req.Body.Reason)
	if err != nil {
		return nil, fleetProblem(err)
	}
	return api.PlaceVehicleHold201JSONResponse(apiHold(placed)), nil
}

// ReleaseVehicleHold ends a hold in the actor's org.
func (s *Server) ReleaseVehicleHold(ctx context.Context, req api.ReleaseVehicleHoldRequestObject) (api.ReleaseVehicleHoldResponseObject, error) {
	released, err := s.fleet().ReleaseHold(ctx, actorFrom(ctx), req.VehicleId, req.HoldId, req.Body.Reason)
	if err != nil {
		return nil, fleetProblem(err)
	}
	return api.ReleaseVehicleHold200JSONResponse(apiHold(released)), nil
}

// ExportVehicles returns the active vehicles of the actor's org as a CSV file.
func (s *Server) ExportVehicles(ctx context.Context, _ api.ExportVehiclesRequestObject) (api.ExportVehiclesResponseObject, error) {
	file, err := s.fleet().ExportVehicles(ctx, actorFrom(ctx).OrgID)
	if err != nil {
		return nil, err
	}
	return api.ExportVehicles200TextcsvResponse{
		Body: bytes.NewReader(file), ContentLength: int64(len(file)),
		Headers: api.ExportVehicles200ResponseHeaders{ContentDisposition: `attachment; filename="vehicles.csv"`},
	}, nil
}

// ImportVehicles adds and updates vehicles in the actor's org from a CSV file.
func (s *Server) ImportVehicles(ctx context.Context, req api.ImportVehiclesRequestObject) (api.ImportVehiclesResponseObject, error) {
	dryRun := req.Params.DryRun != nil && *req.Params.DryRun
	result, err := s.fleet().ImportVehicles(ctx, actorFrom(ctx), req.Body, dryRun)
	if rows, ok := errors.AsType[fleet.RowErrors](err); ok {
		detail := "Nothing was saved. Correct the rows listed in errors, then import the file again."
		return api.ImportVehicles422ApplicationProblemPlusJSONResponse{
			Status: http.StatusUnprocessableEntity, Code: "import_rejected", Title: "The file has errors",
			Detail: &detail, Errors: each(rows, apiImportIssue),
		}, nil
	}
	if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
		return nil, &problemError{
			status: http.StatusRequestEntityTooLarge, code: "file_too_large", title: "File too large",
			detail: "The file can be up to 1 MiB. Split it into smaller ones.",
		}
	}
	if err != nil {
		return nil, fleetProblem(err)
	}
	return api.ImportVehicles200JSONResponse{
		DryRun: dryRun, Created: result.Created, Updated: result.Updated, Unchanged: result.Unchanged,
		Warnings: each(result.Warnings, apiImportIssue),
	}, nil
}

func (s *Server) fleet() fleet.Store { return fleet.Store{Pool: s.Pool, Clock: s.Clock} }

func apiSite(s fleet.Site) api.Site {
	return api.Site{Id: s.ID, Name: s.Name, TimeZone: s.TimeZone, Status: api.SiteLifecycle(s.Status)}
}

func apiVehicleType(t fleet.Type) api.VehicleType {
	return api.VehicleType{
		Id: t.ID, Name: t.Name, InspectionTypes: convert[api.InspectionType](t.InspectionTypes), RuleSet: api.RuleSet(t.RuleSet),
		CanTow: t.CanTow, CanBeTowed: t.CanBeTowed,
	}
}

func apiVehicle(v fleet.Vehicle) api.Vehicle {
	out := api.Vehicle{
		Id: v.ID, UnitNumber: v.UnitNumber, TypeId: v.TypeID, SiteId: v.SiteID,
		Vin: orNull(v.VIN), SerialNumber: orNull(v.SerialNumber), Plate: orNull(v.Plate),
		MeterUnit: api.MeterUnit(v.MeterUnit), Status: api.VehicleLifecycle(v.Status), VehicleStatus: v.VehicleStatus, Warnings: v.Warnings(),
	}
	if v.Hold != nil {
		out.Hold = new(apiHold(*v.Hold))
	}
	return out
}

func apiHold(h fleet.Hold) api.VehicleHold {
	out := api.VehicleHold{Id: h.ID, Reason: h.Reason, PlacedBy: h.PlacedBy, PlacedAt: h.PlacedAt.UTC()}
	if r := h.Release; r != nil {
		out.ReleasedBy, out.ReleasedAt, out.ReleaseReason = &r.By, new(r.At.UTC()), &r.Reason
	}
	return out
}

func apiImportIssue(i fleet.RowIssue) api.VehicleImportIssue {
	return api.VehicleImportIssue{Row: i.Row, Column: i.Column, Message: i.Message}
}

// each never returns nil, which JSON would show as null.
func each[From, To any](values []From, turn func(From) To) []To {
	out := make([]To, len(values))
	for i, v := range values {
		out[i] = turn(v)
	}
	return out
}

func orEmpty(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

func orNull(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}

// fleetProblem turns the errors that a client can act on into problems.
func fleetProblem(err error) error {
	if e, ok := errors.AsType[users.InvalidError](err); ok {
		return invalid(e.Error())
	}
	switch {
	case errors.Is(err, fleet.ErrNotFound):
		return &problemError{status: http.StatusNotFound, code: "not_found", title: "Not found"}
	case errors.Is(err, fleet.ErrNameTaken):
		return &problemError{status: http.StatusConflict, code: "name_taken", title: "Name in use", detail: err.Error()}
	case errors.Is(err, fleet.ErrUnitNumberTaken):
		return &problemError{status: http.StatusConflict, code: "unit_number_taken", title: "Unit number in use", detail: err.Error()}
	case errors.Is(err, fleet.ErrSiteRetired):
		return &problemError{status: http.StatusConflict, code: "site_retired", title: "Site retired", detail: err.Error()}
	case errors.Is(err, fleet.ErrVehicleRetired):
		return &problemError{status: http.StatusConflict, code: "vehicle_retired", title: "Vehicle retired", detail: err.Error()}
	case errors.Is(err, fleet.ErrAlreadyHeld):
		return &problemError{status: http.StatusConflict, code: "already_held", title: "Already held", detail: err.Error()}
	case errors.Is(err, fleet.ErrHoldReleased):
		return &problemError{status: http.StatusConflict, code: "hold_released", title: "Hold released", detail: err.Error()}
	}
	return err
}
