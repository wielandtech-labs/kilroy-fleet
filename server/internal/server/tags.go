// SPDX-License-Identifier: AGPL-3.0-or-later

package server

import (
	"bytes"
	"context"
	"errors"
	"net/http"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/inspections"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/labels"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/tags"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/users"
)

// ListTags returns one page of the actor's org. The cursor is the last tag's ID.
func (s *Server) ListTags(ctx context.Context, req api.ListTagsRequestObject) (api.ListTagsResponseObject, error) {
	page, err := readPage(req.Params.Limit, req.Params.Cursor)
	if err != nil {
		return nil, err
	}
	if status := req.Params.Status; status != nil && !status.Valid() {
		return nil, invalid("there is no tag status with this name")
	}
	found, err := s.tags().List(ctx, actorFrom(ctx).OrgID, req.Params.Status, page.after, page.fetch())
	if err != nil {
		return nil, err
	}
	found, next := cut(page, found, func(t tags.Tag) string { return t.ID.String() })
	return api.ListTags200JSONResponse{Items: each(found, apiTag), NextCursor: next}, nil
}

// CreateTags adds a batch of unassigned tags to the actor's org.
func (s *Server) CreateTags(ctx context.Context, req api.CreateTagsRequestObject) (api.CreateTagsResponseObject, error) {
	created, err := s.tags().Create(ctx, actorFrom(ctx), req.Body.Count)
	if err != nil {
		return nil, tagProblem(err)
	}
	return api.CreateTags201JSONResponse{Items: each(created, apiTag)}, nil
}

// LookUpTag finds a tag of the actor's org by its address.
func (s *Server) LookUpTag(ctx context.Context, req api.LookUpTagRequestObject) (api.LookUpTagResponseObject, error) {
	t, err := s.tags().LookUp(ctx, actorFrom(ctx).OrgID, req.Body.Address)
	if err != nil {
		return nil, tagProblem(err)
	}
	return api.LookUpTag200JSONResponse(apiTag(t)), nil
}

// AssignTag puts a tag in a zone of a vehicle in the actor's org.
func (s *Server) AssignTag(ctx context.Context, req api.AssignTagRequestObject) (api.AssignTagResponseObject, error) {
	to := tags.Place{VehicleID: req.Body.VehicleId, ZoneID: req.Body.ZoneId}
	t, err := s.tags().Assign(ctx, actorFrom(ctx), req.TagId, to, req.Body.Move != nil && *req.Body.Move)
	if err != nil {
		return nil, tagProblem(err)
	}
	return api.AssignTag200JSONResponse(apiTag(t)), nil
}

// ReplaceTag retires a tag in the actor's org and puts another one in its zone.
func (s *Server) ReplaceTag(ctx context.Context, req api.ReplaceTagRequestObject) (api.ReplaceTagResponseObject, error) {
	t, err := s.tags().Replace(ctx, actorFrom(ctx), req.TagId, req.Body.NewTagId, req.Body.Reason, req.Body.Move != nil && *req.Body.Move)
	if err != nil {
		return nil, tagProblem(err)
	}
	return api.ReplaceTag200JSONResponse(apiTag(t)), nil
}

// RetireTag takes a tag in the actor's org out of use.
func (s *Server) RetireTag(ctx context.Context, req api.RetireTagRequestObject) (api.RetireTagResponseObject, error) {
	t, err := s.tags().Retire(ctx, actorFrom(ctx), req.TagId, req.Body.Reason)
	if err != nil {
		return nil, tagProblem(err)
	}
	return api.RetireTag200JSONResponse(apiTag(t)), nil
}

// ListTagAssignments returns one page of the actor's org. The cursor is the last
// assignment's ID.
func (s *Server) ListTagAssignments(ctx context.Context, req api.ListTagAssignmentsRequestObject) (api.ListTagAssignmentsResponseObject, error) {
	page, err := readPage(req.Params.Limit, req.Params.Cursor)
	if err != nil {
		return nil, err
	}
	filter := tags.Filter{TagID: req.Params.TagId, VehicleID: req.Params.VehicleId, ZoneID: req.Params.ZoneId, At: req.Params.At}
	found, err := s.tags().ListAssignments(ctx, actorFrom(ctx).OrgID, filter, page.after, page.fetch())
	if err != nil {
		return nil, err
	}
	found, next := cut(page, found, func(a tags.Assignment) string { return a.ID.String() })
	return api.ListTagAssignments200JSONResponse{Items: each(found, apiTagAssignment), NextCursor: next}, nil
}

// ListVehicleZones returns one page of the actor's org. The cursor is the last vehicle's ID.
func (s *Server) ListVehicleZones(ctx context.Context, req api.ListVehicleZonesRequestObject) (api.ListVehicleZonesResponseObject, error) {
	page, err := readPage(req.Params.Limit, req.Params.Cursor)
	if err != nil {
		return nil, err
	}
	found, err := s.tags().ListVehicleZones(ctx, actorFrom(ctx).OrgID, req.Params.VehicleId, page.after, page.fetch())
	if err != nil {
		return nil, err
	}
	found, next := cut(page, found, func(v tags.VehicleZones) string { return v.VehicleID.String() })
	return api.ListVehicleZones200JSONResponse{NextCursor: next, Items: each(found, func(v tags.VehicleZones) api.VehicleZones {
		return api.VehicleZones{VehicleId: v.VehicleID, Zones: each(v.Zones, func(z tags.Zone) api.VehicleZone {
			out := api.VehicleZone{ZoneId: z.ID, Name: z.Name, InUse: z.InUse, RequiresScan: z.RequiresScan}
			if z.Tag != nil {
				t := apiTag(*z.Tag)
				out.Tag = &t
			}
			return out
		})}
	})}, nil
}

// PrintTagLabels makes a PDF of labels for tags in the actor's org.
func (s *Server) PrintTagLabels(ctx context.Context, req api.PrintTagLabelsRequestObject) (api.PrintTagLabelsResponseObject, error) {
	if !req.Body.Size.Valid() {
		return nil, invalid("there is no label size with this name")
	}
	found, err := s.tags().Labels(ctx, actorFrom(ctx).OrgID, s.PublicURL, req.Body.TagIds)
	if err != nil {
		return nil, tagProblem(err)
	}
	var file bytes.Buffer
	if err := labels.Write(&file, req.Body.Size, found, s.Clock.Now()); err != nil {
		return nil, err
	}
	return api.PrintTagLabels200ApplicationpdfResponse{Body: &file, ContentLength: int64(file.Len())}, nil
}

// ListTagRepairTasks returns one page of the actor's org. The cursor is the last task's ID.
func (s *Server) ListTagRepairTasks(ctx context.Context, req api.ListTagRepairTasksRequestObject) (api.ListTagRepairTasksResponseObject, error) {
	page, err := readPage(req.Params.Limit, req.Params.Cursor)
	if err != nil {
		return nil, err
	}
	found, err := s.tags().ListRepairTasks(ctx, actorFrom(ctx).OrgID, page.after, page.fetch())
	if err != nil {
		return nil, err
	}
	found, next := cut(page, found, func(t tags.RepairTask) string { return t.ID.String() })
	return api.ListTagRepairTasks200JSONResponse{NextCursor: next, Items: each(found, func(t tags.RepairTask) api.TagRepairTask {
		return api.TagRepairTask{
			Id: t.ID, VehicleId: t.Place.VehicleID, ZoneId: t.Place.ZoneID, ZoneName: t.ZoneName, ReportCount: int(t.Reports),
			FirstReportedAt: t.FirstReportedAt.UTC(), LastReportedAt: t.LastReportedAt.UTC(), LastReason: api.NoScanReason(t.LastReason),
			LastInspectionId: t.LastInspection, PhotoIds: t.PhotoIDs,
		}
	})}, nil
}

// CloseTagRepairTask closes a task in the actor's org by hand.
func (s *Server) CloseTagRepairTask(ctx context.Context, req api.CloseTagRepairTaskRequestObject) (api.CloseTagRepairTaskResponseObject, error) {
	if err := s.tags().CloseRepairTask(ctx, actorFrom(ctx), req.TagRepairTaskId, req.Body.Reason); err != nil {
		return nil, tagProblem(err)
	}
	return api.CloseTagRepairTask204Response{}, nil
}

// ListUnverifiedZones returns one page of the actor's org. The cursor is the last vehicle's ID.
func (s *Server) ListUnverifiedZones(ctx context.Context, req api.ListUnverifiedZonesRequestObject) (api.ListUnverifiedZonesResponseObject, error) {
	page, err := readPage(req.Params.Limit, req.Params.Cursor)
	if err != nil {
		return nil, err
	}
	found, err := s.inspections().UnverifiedZones(ctx, actorFrom(ctx).OrgID, page.after, page.fetch())
	if err != nil {
		return nil, err
	}
	found, next := cut(page, found, func(u inspections.UnverifiedZones) string { return u.VehicleID.String() })
	return api.ListUnverifiedZones200JSONResponse{NextCursor: next, Items: each(found, func(u inspections.UnverifiedZones) api.UnverifiedZones {
		return api.UnverifiedZones{VehicleId: u.VehicleID, ZoneCount: int(u.Zones), UnverifiedCount: int(u.Unverified)}
	})}, nil
}

func (s *Server) tags() tags.Store { return tags.Store{Pool: s.Pool, Clock: s.Clock} }

func apiTag(t tags.Tag) api.Tag {
	out := api.Tag{Id: t.ID, PublicId: t.PublicID, Status: t.Status, CreatedAt: t.CreatedAt.UTC(), RetiredReason: t.RetiredReason}
	if t.RetiredAt != nil {
		at := t.RetiredAt.UTC()
		out.RetiredAt = &at
	}
	if t.Assignment != nil {
		a := apiTagAssignment(*t.Assignment)
		out.Assignment = &a
	}
	return out
}

func apiTagAssignment(a tags.Assignment) api.TagAssignment {
	out := api.TagAssignment{Id: a.ID, TagId: a.TagID, VehicleId: a.VehicleID, ZoneId: a.ZoneID, StartedAt: a.StartedAt.UTC()}
	if a.EndedAt != nil {
		at := a.EndedAt.UTC()
		out.EndedAt = &at
	}
	return out
}

// tagProblem turns the errors that a client can act on into problems.
func tagProblem(err error) error {
	if e, ok := errors.AsType[users.InvalidError](err); ok {
		return invalid(e.Error())
	}
	conflict := func(code, title string) error {
		return &problemError{status: http.StatusConflict, code: code, title: title, detail: err.Error()}
	}
	switch {
	case errors.Is(err, tags.ErrNotFound), errors.Is(err, tags.ErrTaskNotFound):
		return &problemError{status: http.StatusNotFound, code: "not_found", title: "Not found"}
	case errors.Is(err, tags.ErrZoneHasTag):
		return conflict("zone_has_tag", "Zone has a tag")
	case errors.Is(err, tags.ErrInUse):
		return conflict("tag_in_use", "Tag in use")
	case errors.Is(err, tags.ErrUnusable):
		return conflict("tag_unusable", "Tag cannot be used")
	case errors.Is(err, tags.ErrUnassigned):
		return conflict("tag_unassigned", "Tag is in no zone")
	case errors.Is(err, tags.ErrVehicleRetired):
		return conflict("vehicle_retired", "Vehicle retired")
	}
	return err
}
