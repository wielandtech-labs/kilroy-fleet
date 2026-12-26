// SPDX-License-Identifier: AGPL-3.0-or-later

package server

import (
	"context"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
)

// minimumAppVersion is the oldest driver app this server works with. Raise it when an
// API change breaks older apps.
const minimumAppVersion = "0.0.0"

// GetMeta describes this server to the driver app before sign-in.
func (s *Server) GetMeta(context.Context, api.GetMetaRequestObject) (api.GetMetaResponseObject, error) {
	return api.GetMeta200JSONResponse{
		ServerVersion:     s.Version,
		OrganizationName:  "", // organizations do not exist yet
		MinimumAppVersion: minimumAppVersion,
	}, nil
}
