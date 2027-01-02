// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/verdict"
)

func TestRunRejectsInvalidCommands(t *testing.T) {
	for _, args := range [][]string{
		nil, {"help"}, {"serve", "extra"}, {"admin"}, {"admin", "delete"}, {"admin", "create"},
		{"admin", "create", "--org", "Example Freight", "--name", "Dana"},
		{"admin", "create", "--org", "Example Freight", "--name", "Dana", "--email", "dana@example.com", "extra"},
		{"admin", "create", "--password", "x"},
		{"admin", "reset-link"}, {"admin", "reset-link", "--email", "dana@example.com", "--org", "x"},
		{"verdicts"}, {"verdicts", "recompute", "extra"}, {"verdicts", "recompute", "--org", "x"},
		{"backup"}, {"backup", "confirm", "all.tar"}, {"backup", "all.tar"}, {"backup", "--file", "all.tar", "extra"}, {"restore"}, {"restore", "--file", "all.tar", "--include-tag-keys"},
	} {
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

func TestDescribeVerdict(t *testing.T) {
	for want, v := range map[string]verdict.Verdict{
		"strong":                 {Verdict: "strong"},
		"basic [clock_skew]":     {Verdict: "basic", Flags: []string{"clock_skew"}},
		"rejected (a, b) [c, d]": {Verdict: "rejected", Reasons: []string{"a", "b"}, Flags: []string{"c", "d"}},
	} {
		if got := describe(v); got != want {
			t.Errorf("described as %q, want %q", got, want)
		}
	}
}
