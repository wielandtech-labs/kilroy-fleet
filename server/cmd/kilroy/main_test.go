// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"errors"
	"io"
	"strings"
	"testing"
)

func TestRunRejectsUnknownCommands(t *testing.T) {
	for _, args := range [][]string{nil, {"help"}, {"serve", "extra"}} {
		if err := run(t.Context(), args, func(string) string { return "" }, io.Discard); !errors.Is(err, errUsage) {
			t.Errorf("run(%q) = %v, want the usage error", args, err)
		}
	}
}

func TestRunFailsOnInvalidSettings(t *testing.T) {
	for _, command := range []string{"serve", "migrate"} {
		err := run(t.Context(), []string{command}, func(string) string { return "" }, io.Discard)
		if err == nil || !strings.Contains(err.Error(), "KILROY_DATABASE_URL is not set") {
			t.Errorf("%s: error = %v, want one that names KILROY_DATABASE_URL", command, err)
		}
	}
}
