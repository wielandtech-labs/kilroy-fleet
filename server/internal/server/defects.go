// SPDX-License-Identifier: AGPL-3.0-or-later

package server

import (
	"context"
	"errors"
	"net/http"
	"slices"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/access"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/defects"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/users"
)

// ListDefects returns one page of the actor's org. The cursor is the last defect's position.
func (s *Server) ListDefects(ctx context.Context, req api.ListDefectsRequestObject) (api.ListDefectsResponseObject, error) {
	p := req.Params
	page, err := readPage(p.Limit, nil)
	if err != nil {
		return nil, err
	}
	var after *defects.Position
	if p.Cursor != nil {
		position, err := defects.ParsePosition(*p.Cursor)
		if err != nil {
			return nil, defectProblem(err)
		}
		after = &position
	}
	statuses := orNone(p.Status)
	if slices.ContainsFunc(statuses, func(status api.DefectStatus) bool { return !status.Valid() }) {
		return nil, invalid("there is no defect status with this name")
	}
	if p.Severity != nil && !p.Severity.Valid() {
		return nil, invalid("there is no severity with this name")
	}
	order := api.DefectOrderMostUrgent
	if p.Order != nil {
		order = *p.Order
	}
	if !order.Valid() {
		return nil, invalid("there is no order with this name")
	}
	filter := defects.Filter{
		Severity: p.Severity, SiteID: p.SiteId, VehicleID: p.VehicleId, ComponentID: p.ComponentId, ComponentName: p.ComponentName,
		Assignee: p.AssigneeId, From: p.From, To: p.To,
	}
	if len(statuses) > 0 {
		filter.Statuses = texts(statuses)
	}
	found, err := s.defects().List(ctx, actorFrom(ctx).OrgID, filter, order, after, page.fetch())
	if err != nil {
		return nil, defectProblem(err)
	}
	found, next := cut(page, found, func(d defects.Defect) string { return d.Position().String() })
	return api.ListDefects200JSONResponse{Items: each(found, apiDefect), NextCursor: next}, nil
}

// CountDefects counts the defects of the actor's org.
func (s *Server) CountDefects(ctx context.Context, req api.CountDefectsRequestObject) (api.CountDefectsResponseObject, error) {
	p := req.Params
	if p.Severity != nil && !p.Severity.Valid() {
		return nil, invalid("there is no severity with this name")
	}
	counts, err := s.defects().Count(ctx, actorFrom(ctx).OrgID, defects.Filter{
		Severity: p.Severity, SiteID: p.SiteId, VehicleID: p.VehicleId, ComponentID: p.ComponentId, ComponentName: p.ComponentName,
		Assignee: p.AssigneeId, From: p.From, To: p.To,
	})
	if err != nil {
		return nil, err
	}
	return api.CountDefects200JSONResponse{Pending: int(counts.Pending), Fixed: int(counts.Fixed)}, nil
}

// GetDefect returns one defect of the actor's org.
func (s *Server) GetDefect(ctx context.Context, req api.GetDefectRequestObject) (api.GetDefectResponseObject, error) {
	found, err := s.defects().Get(ctx, actorFrom(ctx).OrgID, req.DefectId)
	if err != nil {
		return nil, defectProblem(err)
	}
	return api.GetDefect200JSONResponse(apiDefectDetail(found)), nil
}

// CreateDefect adds a defect to the actor's org that no inspection found.
func (s *Server) CreateDefect(ctx context.Context, req api.CreateDefectRequestObject) (api.CreateDefectResponseObject, error) {
	b := req.Body
	created, err := s.defects().Create(ctx, actorFrom(ctx), defects.New{
		VehicleID: b.VehicleId, ComponentID: b.ComponentId, Severity: b.Severity, Note: b.Note, PhotoIDs: orNone(b.PhotoIds),
	})
	if err != nil {
		return nil, defectProblem(err)
	}
	return api.CreateDefect201JSONResponse(apiDefectDetail(created)), nil
}

// ChangeDefectStatus moves a defect in the actor's org to another status.
func (s *Server) ChangeDefectStatus(ctx context.Context, req api.ChangeDefectStatusRequestObject) (api.ChangeDefectStatusResponseObject, error) {
	changed, err := s.defects().ChangeStatus(ctx, actorFrom(ctx), req.DefectId, req.Body.Revision, req.Body.Status, orEmpty(req.Body.Reason))
	if err != nil {
		return nil, defectProblem(err)
	}
	return api.ChangeDefectStatus200JSONResponse(apiDefectDetail(changed)), nil
}

// ChangeDefectSeverity sets the severity of a defect in the actor's org.
func (s *Server) ChangeDefectSeverity(ctx context.Context, req api.ChangeDefectSeverityRequestObject) (api.ChangeDefectSeverityResponseObject, error) {
	changed, err := s.defects().ChangeSeverity(ctx, actorFrom(ctx), req.DefectId, req.Body.Revision, req.Body.Severity, orEmpty(req.Body.Reason))
	if err != nil {
		return nil, defectProblem(err)
	}
	return api.ChangeDefectSeverity200JSONResponse(apiDefectDetail(changed)), nil
}

// AssignDefect gives a defect in the actor's org to a user, or to nobody.
func (s *Server) AssignDefect(ctx context.Context, req api.AssignDefectRequestObject) (api.AssignDefectResponseObject, error) {
	changed, err := s.defects().Assign(ctx, actorFrom(ctx), req.DefectId, req.Body.Revision, req.Body.AssigneeId)
	if err != nil {
		return nil, defectProblem(err)
	}
	return api.AssignDefect200JSONResponse(apiDefectDetail(changed)), nil
}

// CommentOnDefect adds a comment to a defect in the actor's org.
func (s *Server) CommentOnDefect(ctx context.Context, req api.CommentOnDefectRequestObject) (api.CommentOnDefectResponseObject, error) {
	changed, err := s.defects().Comment(ctx, actorFrom(ctx), req.DefectId, req.Body.Revision, req.Body.Text)
	if err != nil {
		return nil, defectProblem(err)
	}
	return api.CommentOnDefect200JSONResponse(apiDefectDetail(changed)), nil
}

// RecordDefectWork adds work to a defect in the actor's org.
func (s *Server) RecordDefectWork(ctx context.Context, req api.RecordDefectWorkRequestObject) (api.RecordDefectWorkResponseObject, error) {
	b := req.Body
	changed, err := s.defects().RecordWork(ctx, actorFrom(ctx), req.DefectId, b.Revision, defects.Work{
		Description: b.Description, Parts: orNone(b.Parts), LaborHours: b.LaborHours, MeterReading: b.MeterReading, PhotoIDs: orNone(b.PhotoIds),
	})
	if err != nil {
		return nil, defectProblem(err)
	}
	return api.RecordDefectWork200JSONResponse(apiDefectDetail(changed)), nil
}

// CertifyDefect resolves a defect in the actor's org with a signed statement.
func (s *Server) CertifyDefect(ctx context.Context, req api.CertifyDefectRequestObject) (api.CertifyDefectResponseObject, error) {
	b := req.Body
	changed, err := s.defects().Certify(ctx, actorFrom(ctx), req.DefectId, b.Revision, defects.NewCertification{
		Kind: b.Kind, StatementVersion: b.StatementVersion, Reason: orEmpty(b.Reason),
	})
	if errors.Is(err, defects.ErrNotConfirmed) && actorFrom(ctx).Method == access.MethodWorkAccount {
		return nil, &problemError{
			status: http.StatusForbidden, code: "work_account_confirmation_needed", title: "Sign in with your work account again",
			detail: "Signing needs a sign-in at the provider in the last 5 minutes.",
		}
	}
	if err != nil {
		return nil, defectProblem(err)
	}
	return api.CertifyDefect200JSONResponse(apiDefectDetail(changed)), nil
}

// CheckCertification compares a signature in the actor's org with its record.
func (s *Server) CheckCertification(ctx context.Context, req api.CheckCertificationRequestObject) (api.CheckCertificationResponseObject, error) {
	check, err := s.defects().CheckCertification(ctx, actorFrom(ctx).OrgID, req.DefectId, req.CertificationId)
	if err != nil {
		return nil, defectProblem(err)
	}
	return api.CheckCertification200JSONResponse{Matches: check.Matches, RecordSha256: check.RecordSHA256, Record: check.Record}, nil
}

// ListCertificationStatements returns what people can sign about a defect.
func (s *Server) ListCertificationStatements(context.Context, api.ListCertificationStatementsRequestObject) (api.ListCertificationStatementsResponseObject, error) {
	return api.ListCertificationStatements200JSONResponse{Statements: defects.Statements}, nil
}

func (s *Server) defects() defects.Store { return defects.Store{Pool: s.Pool, Clock: s.Clock} }

func apiDefect(d defects.Defect) api.Defect {
	out := api.Defect{
		Id: d.ID, Revision: int(d.Revision), VehicleId: d.VehicleID, Status: d.Status, Severity: d.Severity, AssigneeId: d.AssigneeID,
		ReportedAt: d.ReportedAt.UTC(), ReportedBy: d.ReportedBy, InspectionId: d.InspectionID, Note: d.Note, PhotoIds: d.PhotoIDs, NoPhotoReason: d.NoPhotoReason,
	}
	if c := d.Component; c != nil {
		out.ComponentId, out.ZoneName, out.ComponentName = &c.ID, &c.ZoneName, &c.Name
	}
	if c := d.LastCertification; c != nil {
		out.LastCertification = new(apiCertification(*c))
	}
	return out
}

func apiDefectDetail(d defects.Detail) api.DefectDetail {
	return api.DefectDetail{
		Defect:         apiDefect(d.Defect),
		Events:         each(d.Events, defects.Event.API),
		Certifications: each(d.Certifications, apiCertification),
	}
}

func apiCertification(c defects.Certification) api.Certification {
	return api.Certification{
		Id: c.ID, Revision: int(c.Revision), Kind: c.Kind, Reason: c.Reason, Statement: c.Statement,
		StatementVersion: int(c.StatementVersion), SignerId: c.SignerID, SignedAt: c.SignedAt.UTC(), RecordSha256: c.RecordSHA256,
	}
}

// defectProblem turns the errors that a client can act on into problems.
func defectProblem(err error) error {
	if e, ok := errors.AsType[users.InvalidError](err); ok {
		return invalid(e.Error())
	}
	conflict := func(code, title string) error {
		return &problemError{status: http.StatusConflict, code: code, title: title, detail: err.Error()}
	}
	switch {
	case errors.Is(err, defects.ErrNotFound):
		return &problemError{status: http.StatusNotFound, code: "not_found", title: "Not found"}
	case errors.Is(err, defects.ErrLowering):
		return forbidden(err.Error())
	case errors.Is(err, defects.ErrNotConfirmed):
		return &problemError{status: http.StatusForbidden, code: "confirmation_needed", title: "Enter your password again", detail: err.Error()}
	case errors.Is(err, defects.ErrStatementChanged):
		return conflict("statement_changed", "Statement changed")
	case errors.Is(err, defects.ErrChanged):
		return conflict("defect_changed", "Defect changed")
	case errors.Is(err, defects.ErrNotPending):
		return conflict("defect_not_pending", "Defect is not pending")
	case errors.Is(err, defects.ErrVehicleRetired):
		return conflict("vehicle_retired", "Vehicle retired")
	case errors.Is(err, defects.ErrChangeNotAllowed), errors.Is(err, defects.ErrNeedsCertification), errors.Is(err, defects.ErrNeedsReview):
		return conflict("status_change_not_allowed", "Status change not allowed")
	}
	return err
}
