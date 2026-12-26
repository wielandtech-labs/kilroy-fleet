// SPDX-License-Identifier: AGPL-3.0-or-later

// Package migrations holds the database migrations, which are built into the server.
package migrations

import "embed"

// FS holds the goose migrations. They only go forward, so they have no Down section.
//
//go:embed *.sql
var FS embed.FS
