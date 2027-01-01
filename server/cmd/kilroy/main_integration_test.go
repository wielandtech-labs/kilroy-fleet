// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build integration

package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/auth"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/testdb"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/users"
)

// Runs both commands as an operator would, from an empty database to a clean stop.
func TestMigrateThenServe(t *testing.T) {
	env := map[string]string{
		"KILROY_DATABASE_URL": testdb.URL(testdb.NewEmpty(t)),
		"KILROY_LISTEN_ADDR":  "127.0.0.1:0",
		"KILROY_PUBLIC_URL":   "http://localhost",
	}
	getenv := func(name string) string { return env[name] }

	if err := run(t.Context(), []string{"migrate"}, getenv, t.Output()); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if err := run(t.Context(), []string{"serve"}, getenv, t.Output()); err == nil || !strings.Contains(err.Error(), "KILROY_PHOTO_DIR") {
		t.Errorf("serve without a place for photos: error = %v, want one that says what to set", err)
	}
	env["KILROY_PHOTO_DIR"] = t.TempDir()

	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	logs, logWriter := io.Pipe()
	done := make(chan error, 1)
	go func() {
		err := run(ctx, []string{"serve"}, getenv, logWriter)
		_ = logWriter.Close()
		done <- err
	}()

	lines := bufio.NewScanner(logs)
	var address string
	for address == "" && lines.Scan() {
		var line struct{ Msg, Address string }
		if err := json.Unmarshal(lines.Bytes(), &line); err != nil {
			t.Fatalf("log line is not JSON: %s", lines.Text())
		}
		address = line.Address
	}
	if address == "" {
		t.Fatalf("server did not start: %v", <-done)
	}
	go func() { _, _ = io.Copy(io.Discard, logs) }()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+address+"/readyz", nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Errorf("GET /readyz = %d, want 200", res.StatusCode)
	}

	stop()
	if err := <-done; err != nil {
		t.Errorf("serve did not stop cleanly: %v", err)
	}
}

func TestAdminCreate(t *testing.T) {
	pool := testdb.NewEmpty(t)
	env := map[string]string{
		"KILROY_DATABASE_URL": testdb.URL(pool),
		"KILROY_PUBLIC_URL":   "https://kilroy.example.com",
	}
	getenv := func(name string) string { return env[name] }
	create := func(email string) error {
		var out strings.Builder
		err := run(t.Context(), []string{"admin", "create", "--org", "Example Freight", "--name", "Dana", "--email", email}, getenv, &out)
		if err == nil {
			wantResetLink(t, out.String())
		}
		return err
	}
	if err := create("dana@example.com"); err == nil || !strings.Contains(err.Error(), "kilroy migrate") {
		t.Errorf("before migrating: error = %v, want one that says what to run", err)
	}
	if err := run(t.Context(), []string{"migrate"}, getenv, t.Output()); err != nil {
		t.Fatal(err)
	}

	// Two at once: only one org can be the first.
	errs := make(chan error, 2)
	for _, email := range []string{"dana@example.com", "sam@example.com"} {
		go func() { errs <- create(email) }()
	}
	first, second := <-errs, <-errs
	if first != nil {
		first, second = second, first
	}
	if first != nil || !errors.Is(second, users.ErrOrgExists) {
		t.Fatalf("errors = %v and %v, want one success and one refusal", first, second)
	}

	rows, _ := pool.Query(t.Context(), `
		SELECT o.name || ', ' || u.name || ', ' || r.role
		FROM orgs o JOIN users u ON u.org_id = o.id AND u.active JOIN user_roles r ON r.user_id = u.id`)
	got, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0] != "Example Freight, Dana, admin" {
		t.Errorf("created %q", got)
	}

	// The refused attempt left nothing behind.
	var starters string
	err = pool.QueryRow(t.Context(), `
		SELECT string_agg(t.name || ' ' || (SELECT count(*) FROM template_drafts d WHERE d.type_id = t.id), ', ' ORDER BY t.id)
		FROM vehicle_types t`).Scan(&starters)
	if want := "Tractor 2, Trailer 2, Straight truck 2, Bus 2, Concrete mixer 2"; err != nil || starters != want {
		t.Errorf("types with their number of drafts = %q, %v; want %q", starters, err, want)
	}

	var email string
	if err := pool.QueryRow(t.Context(), "SELECT email FROM users").Scan(&email); err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	if err := run(t.Context(), []string{"admin", "reset-link", "--email", email}, getenv, &out); err != nil {
		t.Fatal(err)
	}
	wantResetLink(t, out.String())
	err = run(t.Context(), []string{"admin", "reset-link", "--email", "nobody@example.com"}, getenv, t.Output())
	if !errors.Is(err, auth.ErrUserNotFound) {
		t.Errorf("link for nobody: error = %v", err)
	}
}

func TestVerdictsRecompute(t *testing.T) {
	env := map[string]string{
		"KILROY_DATABASE_URL": testdb.URL(testdb.NewEmpty(t)),
		"KILROY_PUBLIC_URL":   "https://kilroy.example.com",
	}
	getenv := func(name string) string { return env[name] }
	recompute := []string{"verdicts", "recompute", "--save"}
	if err := run(t.Context(), recompute, getenv, t.Output()); err == nil || !strings.Contains(err.Error(), "kilroy migrate") {
		t.Errorf("before migrating: error = %v, want one that says what to run", err)
	}
	if err := run(t.Context(), []string{"migrate"}, getenv, t.Output()); err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	if err := run(t.Context(), recompute, getenv, &out); err != nil || out.String() != "Scans judged: 0. Verdicts that differ: 0.\nNothing to save.\n" {
		t.Errorf("printed %q, %v", out.String(), err)
	}
}

// wantResetLink checks that a command printed a link, and not in a log line, because logs
// are kept.
func wantResetLink(t *testing.T, out string) {
	t.Helper()
	links := 0
	for line := range strings.Lines(out) {
		if strings.HasPrefix(line, "https://kilroy.example.com/reset-password#token=") {
			links++
		} else if strings.Contains(line, "token=") {
			t.Errorf("the link is inside another line: %s", line)
		}
	}
	if links != 1 {
		t.Errorf("printed %d links, want 1:\n%s", links, out)
	}
}
