// SPDX-License-Identifier: AGPL-3.0-or-later

package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"

	"github.com/google/uuid"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/phonesync"
)

// GetSyncReference returns what changed in the actor's org since a cursor.
func (s *Server) GetSyncReference(ctx context.Context, req api.GetSyncReferenceRequestObject) (api.GetSyncReferenceResponseObject, error) {
	page, err := phonesync.Store{Pool: s.Pool}.Read(ctx, actorFrom(ctx).OrgID, orEmpty(req.Params.Cursor))
	if err != nil {
		return nil, err
	}
	return api.GetSyncReference200JSONResponse{
		Reset: page.Reset, Cursor: page.Cursor, More: page.More,
		Sites: each(page.Sites, apiSite), VehicleTypes: each(page.Types, apiVehicleType),
		Vehicles: each(page.Vehicles, apiVehicle), TemplateVersions: each(page.Templates, apiTemplateVersion),
		Tags: each(page.Tags, apiSyncTag), RemovedIds: append([]uuid.UUID{}, page.Removed...),
	}, nil
}

// apiSyncTag hides the public ID, because every role can sync, but only those who manage tags
// may be able to print copies of all QR codes.
func apiSyncTag(t phonesync.Tag) api.SyncTag {
	hash := sha256.Sum256([]byte(t.PublicID))
	return api.SyncTag{Id: t.ID, PublicIdSha256: hex.EncodeToString(hash[:]), VehicleId: t.VehicleID, ZoneId: t.ZoneID}
}
