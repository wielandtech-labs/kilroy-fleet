// SPDX-License-Identifier: AGPL-3.0-or-later

package server

import (
	"context"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/db"
)

// minimumAppVersion is the oldest driver app this server works with. Raise it when an
// API change breaks older apps.
const minimumAppVersion = "0.0.0"

// GetMeta describes this server to the driver app before sign-in.
func (s *Server) GetMeta(ctx context.Context, _ api.GetMetaRequestObject) (api.GetMetaResponseObject, error) {
	name, err := db.New(s.Pool).FirstOrgName(ctx)
	if err != nil {
		return nil, err
	}
	workAccounts, err := s.auth().HasProvider(ctx)
	if err != nil {
		return nil, err
	}
	return api.GetMeta200JSONResponse{
		ServerVersion:     s.Version,
		OrganizationName:  name,
		MinimumAppVersion: minimumAppVersion,
		PublicUrl:         s.PublicURL,
		WorkAccounts:      workAccounts,
	}, nil
}
