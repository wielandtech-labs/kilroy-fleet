// SPDX-License-Identifier: AGPL-3.0-or-later

package server

import (
	"bytes"
	"context"
	"errors"
	"mime"
	"net/http"

	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/exports"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/users"
)

// ListExports returns one page of the actor's org. The cursor is the last export's ID.
func (s *Server) ListExports(ctx context.Context, req api.ListExportsRequestObject) (api.ListExportsResponseObject, error) {
	page, err := readPage(req.Params.Limit, req.Params.Cursor)
	if err != nil {
		return nil, err
	}
	found, err := s.exports().List(ctx, actorFrom(ctx).OrgID, req.Params.VehicleId, page.after, page.fetch())
	if err != nil {
		return nil, err
	}
	found, next := cut(page, found, func(e exports.Export) string { return e.ID.String() })
	return api.ListExports200JSONResponse{Items: each(found, apiExport), NextCursor: next}, nil
}

// CreateExport asks for a file with the inspections of a vehicle in the actor's org.
func (s *Server) CreateExport(ctx context.Context, req api.CreateExportRequestObject) (api.CreateExportResponseObject, error) {
	created, err := s.exports().Create(ctx, actorFrom(ctx), exports.New{
		VehicleID: req.Body.VehicleId, Format: req.Body.Format, From: req.Body.FromDay.Time, To: req.Body.ToDay.Time,
	})
	if err != nil {
		return nil, exportProblem(err)
	}
	return api.CreateExport202JSONResponse(apiExport(created)), nil
}

// DownloadExport returns the file of an export of the actor's org.
func (s *Server) DownloadExport(ctx context.Context, req api.DownloadExportRequestObject) (api.DownloadExportResponseObject, error) {
	file, err := s.exports().File(ctx, actorFrom(ctx).OrgID, req.ExportId)
	if err != nil {
		return nil, exportProblem(err)
	}
	body, length := bytes.NewReader(file.Content), int64(len(file.Content))
	headers := api.DownloadExport200ResponseHeaders{ContentDisposition: attachment(file)}
	if file.Format == api.ExportFormatCsv {
		return api.DownloadExport200TextcsvResponse{Body: body, Headers: headers, ContentLength: length}, nil
	}
	return api.DownloadExport200ApplicationpdfResponse{Body: body, Headers: headers, ContentLength: length}, nil
}

// GetInspectionPdf returns a PDF of an inspection of the actor's org.
func (s *Server) GetInspectionPdf(ctx context.Context, req api.GetInspectionPdfRequestObject) (api.GetInspectionPdfResponseObject, error) {
	file, err := s.exports().Inspection(ctx, actorFrom(ctx).OrgID, req.InspectionId)
	if err != nil {
		return nil, inspectionProblem(err)
	}
	return api.GetInspectionPdf200ApplicationpdfResponse{
		Body: bytes.NewReader(file.Content), ContentLength: int64(len(file.Content)),
		Headers: api.GetInspectionPdf200ResponseHeaders{ContentDisposition: attachment(file)},
	}, nil
}

func (s *Server) exports() exports.Store { return exports.Store{Pool: s.Pool, Clock: s.Clock} }

// attachment tells the browser to save a file. It encodes names with accents.
func attachment(f exports.File) string {
	return mime.FormatMediaType("attachment", map[string]string{"filename": f.Name})
}

func apiExport(e exports.Export) api.Export {
	out := api.Export{
		Id: e.ID, VehicleId: e.VehicleID, Format: api.ExportFormat(e.Format), Status: api.ExportStatus(e.Status),
		FromDay: openapi_types.Date{Time: e.FromDay}, ToDay: openapi_types.Date{Time: e.ToDay},
		RequestedBy: e.RequestedBy, RequestedAt: e.RequestedAt.UTC(),
	}
	if e.Inspections != nil {
		out.Inspections = new(int(*e.Inspections))
	}
	if e.ExpiresAt != nil {
		out.ExpiresAt = new(e.ExpiresAt.UTC())
	}
	return out
}

// exportProblem turns the errors that a client can act on into problems.
func exportProblem(err error) error {
	if e, ok := errors.AsType[users.InvalidError](err); ok {
		return invalid(e.Error())
	}
	problem := func(status int, code, title string) error {
		return &problemError{status: status, code: code, title: title, detail: err.Error()}
	}
	switch {
	case errors.Is(err, exports.ErrNotFound), errors.Is(err, exports.ErrVehicleNotFound):
		return problem(http.StatusNotFound, "not_found", "Not found")
	case errors.Is(err, exports.ErrNotReady):
		return problem(http.StatusConflict, "export_not_ready", "No file yet")
	case errors.Is(err, exports.ErrExpired):
		return problem(http.StatusGone, "export_expired", "Export has expired")
	}
	return err
}
