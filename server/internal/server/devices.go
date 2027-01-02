// SPDX-License-Identifier: AGPL-3.0-or-later

package server

import (
	"context"
	"errors"
	"net/http"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/db"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/devices"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/users"
)

// ListPhones returns one page of the actor's org. The cursor is the last phone's ID.
func (s *Server) ListPhones(ctx context.Context, req api.ListPhonesRequestObject) (api.ListPhonesResponseObject, error) {
	page, err := readPage(req.Params.Limit, req.Params.Cursor)
	if err != nil {
		return nil, err
	}
	found, err := s.devices().Phones(ctx, actorFrom(ctx).OrgID, page.after, page.fetch())
	if err != nil {
		return nil, err
	}
	found, next := cut(page, found, func(p devices.Phone) string { return p.ID.String() })
	return api.ListPhones200JSONResponse{NextCursor: next, Items: each(found, func(p devices.Phone) api.Phone {
		return api.Phone{
			Id: p.ID, Name: p.Name, AppVersion: p.AppVersion, Platform: p.Platform, ReportedBy: p.ReportedBy, ReportedAt: p.ReportedAt.UTC(),
			Held: each(p.Held, func(h devices.Held) api.HeldReport {
				return api.HeldReport{
					Id: h.ID, Kind: h.Kind, DriverId: h.DriverID, UnitNumber: h.UnitNumber, SignedAt: h.SignedAt.UTC(),
					Refusal: h.Refusal, NeedsAttention: h.NeedsAttention,
				}
			}),
		}
	})}, nil
}

// ReportPhone saves what the phone that sends this still holds.
func (s *Server) ReportPhone(ctx context.Context, req api.ReportPhoneRequestObject) (api.ReportPhoneResponseObject, error) {
	if err := s.devices().SaveReport(ctx, actorFrom(ctx), req.PhoneId, *req.Body); err != nil {
		return nil, deviceProblem(err)
	}
	return api.ReportPhone204Response{}, nil
}

// ForgetPhone takes a phone of the actor's org off the list.
func (s *Server) ForgetPhone(ctx context.Context, req api.ForgetPhoneRequestObject) (api.ForgetPhoneResponseObject, error) {
	if err := s.devices().Forget(ctx, actorFrom(ctx), req.PhoneId); err != nil {
		return nil, deviceProblem(err)
	}
	return api.ForgetPhone204Response{}, nil
}

// ListCrashReports returns one page of the actor's org. The cursor is the last report's ID.
func (s *Server) ListCrashReports(ctx context.Context, req api.ListCrashReportsRequestObject) (api.ListCrashReportsResponseObject, error) {
	page, err := readPage(req.Params.Limit, req.Params.Cursor)
	if err != nil {
		return nil, err
	}
	found, err := s.devices().Crashes(ctx, actorFrom(ctx).OrgID, page.after, page.fetch())
	if err != nil {
		return nil, deviceProblem(err)
	}
	found, next := cut(page, found, func(c db.ListCrashReportsRow) string { return c.ID.String() })
	return api.ListCrashReports200JSONResponse{NextCursor: next, Items: each(found, func(c db.ListCrashReportsRow) api.CrashReport {
		return api.CrashReport{
			Id: c.ID, Source: api.CrashSource(c.Source), Version: c.Version, Platform: c.Platform, Screen: c.Screen, Message: c.Message, Stack: c.Stack,
			HappenedAt: c.HappenedAt.UTC(), ReceivedAt: c.ReceivedAt.UTC(), UserId: c.UserID, PhoneName: c.PhoneName,
		}
	})}, nil
}

// ReportCrash saves a crash of the app or the dashboard.
func (s *Server) ReportCrash(ctx context.Context, req api.ReportCrashRequestObject) (api.ReportCrashResponseObject, error) {
	if err := s.devices().SaveCrash(ctx, actorFrom(ctx), req.CrashReportId, *req.Body); err != nil {
		return nil, deviceProblem(err)
	}
	return api.ReportCrash204Response{}, nil
}

func (s *Server) devices() devices.Store { return devices.Store{Pool: s.Pool, Clock: s.Clock} }

// deviceProblem turns the errors that a client can act on into problems.
func deviceProblem(err error) error {
	if e, ok := errors.AsType[users.InvalidError](err); ok {
		return invalid(e.Error())
	}
	switch {
	case errors.Is(err, devices.ErrPhoneNotFound):
		return &problemError{status: http.StatusNotFound, code: "not_found", title: "Not found"}
	case errors.Is(err, devices.ErrTooManyCrashes):
		return &problemError{status: http.StatusTooManyRequests, code: "too_many_crash_reports", title: "Too many crash reports", detail: err.Error()}
	case errors.Is(err, devices.ErrUnknownCursor):
		return invalid("the cursor does not belong to this list; start again from the first page")
	}
	return err
}
