// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build integration

package testdb

import (
	"os"
	"path/filepath"
	"testing"
)

// Tools puts pg_dump and psql of the version of Image on the PATH for one test. They run in a
// container, so that nobody has to install them.
func Tools(t *testing.T) {
	t.Helper()
	folder := t.TempDir()
	for _, name := range []string{"pg_dump", "psql"} {
		script := "#!/bin/sh\nexec docker run --rm --interactive --network host --env PGPASSWORD " + Image + " " + name + ` "$@"` + "\n"
		if err := os.WriteFile(filepath.Join(folder, name), []byte(script), 0o700); err != nil { //nolint:gosec // a program must be executable
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", folder+string(os.PathListSeparator)+os.Getenv("PATH"))
}
