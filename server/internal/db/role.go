// SPDX-License-Identifier: AGPL-3.0-or-later

package db

import (
	"errors"
	"strings"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// appRole is the Postgres role that the server works as. The migrations create it and
// limit what it may do; audit entries, for example, it can add but never change.
const appRole = "kilroy_app"

// UseAppRole makes every connection of a pool work as the application role, whichever
// user it signs in as. Connecting fails until the database is migrated.
func UseAppRole(cfg *pgxpool.Config) {
	cfg.ConnConfig.RuntimeParams["role"] = appRole
}

// IsRoleMissing reports whether err means that the application role does not exist yet,
// because the database was never migrated.
func IsRoleMissing(err error) bool {
	pgErr, ok := errors.AsType[*pgconn.PgError](err)
	const invalidParameterValue = "22023"
	return ok && pgErr.Code == invalidParameterValue && strings.Contains(pgErr.Message, appRole)
}
