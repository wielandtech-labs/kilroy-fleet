// SPDX-License-Identifier: AGPL-3.0-or-later

package server

import (
	"context"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/inspections"
)

// GetLastReport returns what a driver has to review before a pre-trip with a vehicle of the
// actor's org.
func (s *Server) GetLastReport(ctx context.Context, req api.GetLastReportRequestObject) (api.GetLastReportResponseObject, error) {
	review, pending, err := s.inspections().LastReport(ctx, actorFrom(ctx).OrgID, req.VehicleId)
	if err != nil {
		return nil, inspectionProblem(err)
	}
	return api.GetLastReport200JSONResponse{
		LastReport: apiLastReport(review.Last), UnreviewedDefects: each(review.Unreviewed, apiReviewDefect), PendingDefects: each(pending, apiSyncDefect),
	}, nil
}

// SubmitReportReview saves a driver's review in the actor's org.
func (s *Server) SubmitReportReview(ctx context.Context, req api.SubmitReportReviewRequestObject) (api.SubmitReportReviewResponseObject, error) {
	if req.Body.Record.Id != req.ReportReviewId {
		return nil, invalid("the record has another ID than the address")
	}
	saved, err := s.inspections().SubmitReview(ctx, actorFrom(ctx), req.Body.Record, req.Body.PhoneTimeAtSync)
	if err != nil {
		return nil, inspectionProblem(err)
	}
	return api.SubmitReportReview200JSONResponse{
		Record: saved.Record, RecordSha256: saved.RecordSHA256,
		PhoneTimeAtSync: saved.PhoneTime.UTC(), ReceivedAt: saved.ReceivedAt.UTC(), ReviewedAt: saved.ReviewedAt.UTC(),
	}, nil
}

func apiLastReport(r *inspections.LastReport) *api.LastReport {
	if r == nil {
		return nil
	}
	return &api.LastReport{
		InspectionId: r.ID, InspectionType: r.InspectionType, DriverId: r.DriverID, CompletedAt: r.CompletedAt.UTC(),
		Defects: each(r.Defects, apiReviewDefect), Amendments: each(r.Amendments, apiAmendment),
	}
}

func apiReviewDefect(d inspections.ReviewDefect) api.ReviewDefect {
	out := api.ReviewDefect{
		Id: d.ID, Revision: int(d.Revision), ZoneName: d.ZoneName, ComponentName: d.ComponentName, Status: d.Status, Severity: d.Severity,
		ReportedAt: d.ReportedAt.UTC(), Note: d.Note,
	}
	if d.Certification != nil {
		out.Certification = new(apiCertification(*d.Certification))
	}
	return out
}
