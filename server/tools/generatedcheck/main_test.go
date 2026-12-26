// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
)

func TestCheck(t *testing.T) {
	tests := []struct {
		name, script string
		want         []string
	}{
		{"current", "printf same > out.go", nil},
		{"changed", "printf new > out.go", []string{"out.go"}},
		{"added", "printf new > extra.go", []string{"extra.go"}},
		{"removed", "rm out.go", []string{"out.go"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			if out, err := exec.CommandContext(t.Context(), "git", "init", "-q", root).CombinedOutput(); err != nil {
				t.Fatalf("git init: %v\n%s", err, out)
			}
			if err := os.WriteFile(filepath.Join(root, "out.go"), []byte("same"), 0o600); err != nil {
				t.Fatal(err)
			}
			got, err := check(root, []string{"sh", "-c", tt.script})
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("check() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestCheckReportsGeneratorFailure(t *testing.T) {
	root := t.TempDir()
	if out, err := exec.CommandContext(t.Context(), "git", "init", "-q", root).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	if _, err := check(root, []string{"false"}); err == nil {
		t.Error("check() succeeded, want an error")
	}
}
