// SPDX-License-Identifier: AGPL-3.0-or-later

package server

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/db"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/migrate"
)

const readyTimeout = 2 * time.Second

var (
	errDatabaseDown      = errors.New("the database cannot be reached")
	errMigrationsPending = errors.New("database migrations are pending; run `kilroy migrate`")
)

// ready reports why the server cannot do its work yet, or nil if it can.
func (s *Server) ready(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, readyTimeout)
	defer cancel()
	if _, err := db.New(s.Pool).Ping(ctx); db.IsRoleMissing(err) {
		return errMigrationsPending
	} else if err != nil {
		return errors.Join(errDatabaseDown, err)
	}
	pending, err := migrate.Pending(ctx, s.Pool)
	if err != nil {
		return errors.Join(errDatabaseDown, err)
	}
	if pending {
		return errMigrationsPending
	}
	return nil
}

// readyz is public, so it names the problem without the database's own error.
func (s *Server) readyz(w http.ResponseWriter, r *http.Request) {
	err := s.ready(r.Context())
	if err == nil {
		writeText(w, "ready")
		return
	}
	s.Logger.WarnContext(r.Context(), "not ready", "error", err)
	reason := errDatabaseDown
	if errors.Is(err, errMigrationsPending) {
		reason = errMigrationsPending
	}
	writeProblem(w, http.StatusServiceUnavailable, "not_ready", "Not ready", reason.Error())
}
