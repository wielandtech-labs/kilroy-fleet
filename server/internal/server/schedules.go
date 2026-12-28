// SPDX-License-Identifier: AGPL-3.0-or-later

package server

import (
	"context"
	"errors"
	"net/http"

	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/schedules"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/users"
)

// ListSchedules returns one page of the actor's org. The cursor is the last schedule's ID.
func (s *Server) ListSchedules(ctx context.Context, req api.ListSchedulesRequestObject) (api.ListSchedulesResponseObject, error) {
	page, err := readPage(req.Params.Limit, req.Params.Cursor)
	if err != nil {
		return nil, err
	}
	of := schedules.Owner{SiteID: req.Params.SiteId, VehicleID: req.Params.VehicleId}
	found, err := s.schedules().List(ctx, actorFrom(ctx).OrgID, of, page.after, page.fetch())
	if err != nil {
		return nil, err
	}
	found, next := cut(page, found, func(sc schedules.Schedule) string { return sc.ID.String() })
	return api.ListSchedules200JSONResponse{Items: each(found, apiSchedule), NextCursor: next}, nil
}

// SetSiteSchedule adds or replaces the schedule of a site in the actor's org.
func (s *Server) SetSiteSchedule(ctx context.Context, req api.SetSiteScheduleRequestObject) (api.SetSiteScheduleResponseObject, error) {
	saved, err := s.schedules().Set(ctx, actorFrom(ctx), schedules.Owner{SiteID: &req.SiteId}, *req.Body)
	if err != nil {
		return nil, scheduleProblem(err)
	}
	return api.SetSiteSchedule200JSONResponse(apiSchedule(saved)), nil
}

// DeleteSiteSchedule removes the schedule of a site in the actor's org.
func (s *Server) DeleteSiteSchedule(ctx context.Context, req api.DeleteSiteScheduleRequestObject) (api.DeleteSiteScheduleResponseObject, error) {
	if err := s.schedules().Delete(ctx, actorFrom(ctx), schedules.Owner{SiteID: &req.SiteId}); err != nil {
		return nil, scheduleProblem(err)
	}
	return api.DeleteSiteSchedule204Response{}, nil
}

// SetVehicleSchedule adds or replaces the schedule of a vehicle in the actor's org.
func (s *Server) SetVehicleSchedule(ctx context.Context, req api.SetVehicleScheduleRequestObject) (api.SetVehicleScheduleResponseObject, error) {
	saved, err := s.schedules().Set(ctx, actorFrom(ctx), schedules.Owner{VehicleID: &req.VehicleId}, *req.Body)
	if err != nil {
		return nil, scheduleProblem(err)
	}
	return api.SetVehicleSchedule200JSONResponse(apiSchedule(saved)), nil
}

// DeleteVehicleSchedule removes the schedule of a vehicle in the actor's org.
func (s *Server) DeleteVehicleSchedule(ctx context.Context, req api.DeleteVehicleScheduleRequestObject) (api.DeleteVehicleScheduleResponseObject, error) {
	if err := s.schedules().Delete(ctx, actorFrom(ctx), schedules.Owner{VehicleID: &req.VehicleId}); err != nil {
		return nil, scheduleProblem(err)
	}
	return api.DeleteVehicleSchedule204Response{}, nil
}

// ListSiteHolidays returns one page of the actor's org. The cursor is the last holiday's ID.
func (s *Server) ListSiteHolidays(ctx context.Context, req api.ListSiteHolidaysRequestObject) (api.ListSiteHolidaysResponseObject, error) {
	page, err := readPage(req.Params.Limit, req.Params.Cursor)
	if err != nil {
		return nil, err
	}
	found, err := s.schedules().ListHolidays(ctx, actorFrom(ctx).OrgID, req.Params.SiteId, page.after, page.fetch())
	if err != nil {
		return nil, err
	}
	found, next := cut(page, found, func(h schedules.Holiday) string { return h.ID.String() })
	return api.ListSiteHolidays200JSONResponse{Items: each(found, apiSiteHoliday), NextCursor: next}, nil
}

// CreateSiteHoliday adds a holiday to a site in the actor's org.
func (s *Server) CreateSiteHoliday(ctx context.Context, req api.CreateSiteHolidayRequestObject) (api.CreateSiteHolidayResponseObject, error) {
	added, err := s.schedules().AddHoliday(ctx, actorFrom(ctx), schedules.Holiday{
		SiteID: req.Body.SiteId, Day: req.Body.Day.Time, Name: req.Body.Name,
	})
	if err != nil {
		return nil, scheduleProblem(err)
	}
	return api.CreateSiteHoliday201JSONResponse(apiSiteHoliday(added)), nil
}

// DeleteSiteHoliday removes a holiday from a site in the actor's org.
func (s *Server) DeleteSiteHoliday(ctx context.Context, req api.DeleteSiteHolidayRequestObject) (api.DeleteSiteHolidayResponseObject, error) {
	if err := s.schedules().DeleteHoliday(ctx, actorFrom(ctx), req.SiteHolidayId); err != nil {
		return nil, scheduleProblem(err)
	}
	return api.DeleteSiteHoliday204Response{}, nil
}

// ListUnusedDays returns one page of the actor's org. The cursor is the last record's ID.
func (s *Server) ListUnusedDays(ctx context.Context, req api.ListUnusedDaysRequestObject) (api.ListUnusedDaysResponseObject, error) {
	page, err := readPage(req.Params.Limit, req.Params.Cursor)
	if err != nil {
		return nil, err
	}
	found, err := s.schedules().ListUnusedDays(ctx, actorFrom(ctx).OrgID, req.Params.VehicleId, page.after, page.fetch())
	if err != nil {
		return nil, err
	}
	found, next := cut(page, found, func(u schedules.UnusedDay) string { return u.ID.String() })
	return api.ListUnusedDays200JSONResponse{Items: each(found, apiUnusedDay), NextCursor: next}, nil
}

// CreateUnusedDay marks a vehicle in the actor's org as not used on a day.
func (s *Server) CreateUnusedDay(ctx context.Context, req api.CreateUnusedDayRequestObject) (api.CreateUnusedDayResponseObject, error) {
	added, err := s.schedules().AddUnusedDay(ctx, actorFrom(ctx), schedules.UnusedDay{
		VehicleID: req.Body.VehicleId, Day: req.Body.Day.Time, Reason: req.Body.Reason,
	})
	if err != nil {
		return nil, scheduleProblem(err)
	}
	return api.CreateUnusedDay201JSONResponse(apiUnusedDay(added)), nil
}

// DeleteUnusedDay takes back that a vehicle in the actor's org is not used on a day.
func (s *Server) DeleteUnusedDay(ctx context.Context, req api.DeleteUnusedDayRequestObject) (api.DeleteUnusedDayResponseObject, error) {
	if err := s.schedules().DeleteUnusedDay(ctx, actorFrom(ctx), req.UnusedDayId); err != nil {
		return nil, scheduleProblem(err)
	}
	return api.DeleteUnusedDay204Response{}, nil
}

func (s *Server) schedules() schedules.Store { return schedules.Store{Pool: s.Pool, Clock: s.Clock} }

func apiSchedule(s schedules.Schedule) api.Schedule {
	return api.Schedule{Id: s.ID, SiteId: s.SiteID, VehicleId: s.VehicleID, Weekdays: s.Weekdays, Inspections: s.Inspections}
}

func apiSiteHoliday(h schedules.Holiday) api.SiteHoliday {
	return api.SiteHoliday{Id: h.ID, SiteId: h.SiteID, Day: openapi_types.Date{Time: h.Day}, Name: h.Name}
}

func apiUnusedDay(u schedules.UnusedDay) api.UnusedDay {
	return api.UnusedDay{Id: u.ID, VehicleId: u.VehicleID, Day: openapi_types.Date{Time: u.Day}, Reason: u.Reason}
}

// scheduleProblem turns the errors that a client can act on into problems.
func scheduleProblem(err error) error {
	if e, ok := errors.AsType[users.InvalidError](err); ok {
		return invalid(e.Error())
	}
	conflict := func(code, title string) error {
		return &problemError{status: http.StatusConflict, code: code, title: title, detail: err.Error()}
	}
	switch {
	case errors.Is(err, schedules.ErrNotFound):
		return &problemError{status: http.StatusNotFound, code: "not_found", title: "Not found"}
	case errors.Is(err, schedules.ErrDayStarted):
		return conflict("day_started", "Day has started")
	case errors.Is(err, schedules.ErrDayTaken):
		return conflict("day_taken", "Day already marked")
	case errors.Is(err, schedules.ErrDone):
		return conflict("inspection_done", "Inspection was done")
	case errors.Is(err, schedules.ErrExcused):
		return conflict("already_excused", "Already excused")
	case errors.Is(err, schedules.ErrNotExcused):
		return conflict("not_excused", "Not excused")
	}
	return err
}
