// SPDX-License-Identifier: AGPL-3.0-or-later

package server

import (
	"context"

	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/today"
)

// GetToday counts what needs attention in the actor's org, or at one of its sites.
func (s *Server) GetToday(ctx context.Context, req api.GetTodayRequestObject) (api.GetTodayResponseObject, error) {
	n, err := today.Store{Pool: s.Pool, Clock: s.Clock, Inspections: s.inspections()}.Count(ctx, actorFrom(ctx).OrgID, req.Params.SiteId)
	if err != nil {
		return nil, fleetProblem(err)
	}
	return api.GetToday200JSONResponse{
		AsOf: n.AsOf.UTC(), FromDay: openapi_types.Date{Time: n.FromDay}, ToDay: openapi_types.Date{Time: n.ToDay},
		MissedInspections: n.Missed, LateInspections: n.Late,
		DoNotOperateVehicles: int(n.DoNotOperate), SafetyDefects: int(n.SafetyDefects),
		UnverifiedInspections: n.Unverified, RejectedInspections: n.Rejected,
		PhonesNeedingAttention: int(n.Phones),
	}, nil
}
