// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build integration

package main

import (
	"archive/tar"
	"errors"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/backup"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/testdb"
)

// Runs the commands as an operator would, from one server to another.
func TestBackupAndRestoreCommands(t *testing.T) {
	testdb.Tools(t)
	key := strings.Repeat("ab", 32)
	pool := testdb.NewEmpty(t)
	env := map[string]string{
		"KILROY_DATABASE_URL": testdb.URL(pool), "KILROY_PUBLIC_URL": "https://kilroy.example.com", "KILROY_PHOTO_DIR": t.TempDir(),
	}
	kilroy := func(env map[string]string, args ...string) (string, error) {
		var out strings.Builder
		err := run(t.Context(), args, func(name string) string { return env[name] }, &out)
		return out.String(), err
	}
	must := func(env map[string]string, args ...string) string {
		t.Helper()
		out, err := kilroy(env, args...)
		if err != nil {
			t.Fatalf("%q: %v", args, err)
		}
		return out
	}
	folder := t.TempDir()
	file := filepath.Join(folder, "kilroy.tar")
	if _, err := kilroy(env, "backup", "--file", file); err == nil || !strings.Contains(err.Error(), "kilroy migrate") {
		t.Errorf("backup before migrating: %v, want an error that says what to run", err)
	}
	must(env, "migrate")
	must(env, "admin", "create", "--org", "Example Freight", "--name", "Dana", "--email", "dana@example.com")
	if _, err := kilroy(env, "backup", "--file", file, "--include-tag-keys"); err == nil || !strings.Contains(err.Error(), "KILROY_TAG_KEYS") {
		t.Errorf("backup with tag keys that are not set: %v", err)
	}
	if left, _ := os.ReadDir(folder); len(left) > 0 {
		t.Errorf("failed backups left %v", left)
	}

	env["KILROY_TAG_KEYS"] = "2:" + key
	_, err := pool.Exec(t.Context(), `INSERT INTO tags (id, org_id, public_id, status, created_at, uid, key_version, read_key_number)
		SELECT gen_random_uuid(), id, repeat('a', 26), 'unassigned', now(), '\x04de5f1eacc040', 2, 0 FROM orgs`)
	if err != nil {
		t.Fatal(err)
	}
	if out := must(env, "backup", "--file", file); strings.Contains(out, key) {
		t.Error("the log shows a master key")
	}
	if _, found := entries(t, file)["tag-keys"]; found {
		t.Error("the master keys are in a backup that nobody asked to have them in")
	}
	if info, err := os.Stat(file); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("the file has the rights %v, %v", info.Mode(), err)
	}
	if _, err := kilroy(env, "backup", "--file", file); err == nil || !strings.Contains(err.Error(), "exists already") {
		t.Errorf("backup over another file: %v", err)
	}
	withKeys := filepath.Join(folder, "keys.tar")
	must(env, "backup", "--file", withKeys, "--include-tag-keys")
	if got := entries(t, withKeys)["tag-keys"]; got != "2:"+key+"\n" {
		t.Error("the backup has other master keys")
	}

	// Two files were saved, and a third backup went somewhere else.
	must(env, "backup", "confirm")
	var saved int
	if err := pool.QueryRow(t.Context(), "SELECT count(*) FROM audit_entries WHERE action = 'backup.saved'").Scan(&saved); err != nil || saved != 3 {
		t.Errorf("the log has %d saved backups, %v, want 3", saved, err)
	}

	if _, err := kilroy(env, "restore", "--file", file); !errors.Is(err, backup.ErrNotEmpty) {
		t.Errorf("restore over a database that is in use: %v", err)
	}
	other := maps.Clone(env)
	other["KILROY_DATABASE_URL"], other["KILROY_PHOTO_DIR"] = testdb.URL(testdb.NewEmpty(t)), t.TempDir()
	delete(other, "KILROY_TAG_KEYS")
	out := must(other, "restore", "--file", withKeys)
	for _, want := range []string{"with 0 photos", "sign in again", "tag-keys", "lacks version 2, the master key of 1 tags"} {
		if !strings.Contains(out, want) {
			t.Errorf("restore printed no %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, key) {
		t.Error("restore shows a master key")
	}
	must(other, "migrate")
	must(other, "admin", "reset-link", "--email", "dana@example.com")
}

func entries(t *testing.T, name string) map[string]string {
	t.Helper()
	file, err := os.Open(name)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = file.Close() }()
	found := map[string]string{}
	for r := tar.NewReader(file); ; {
		h, err := r.Next()
		if errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			t.Fatal(err)
		}
		content, err := io.ReadAll(r)
		if err != nil {
			t.Fatal(err)
		}
		found[h.Name] = string(content)
	}
	if !slices.Contains(slices.Collect(maps.Keys(found)), "database.sql.gz") {
		t.Fatalf("%s has no database", name)
	}
	return found
}
