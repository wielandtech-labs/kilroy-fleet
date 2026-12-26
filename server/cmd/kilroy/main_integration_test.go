// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build integration

package main

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"testing"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/testdb"
)

// Runs both commands as an operator would, from an empty database to a clean stop.
func TestMigrateThenServe(t *testing.T) {
	env := map[string]string{
		"KILROY_DATABASE_URL": testdb.URL(testdb.NewEmpty(t)),
		"KILROY_LISTEN_ADDR":  "127.0.0.1:0",
	}
	getenv := func(name string) string { return env[name] }

	if err := run(t.Context(), []string{"migrate"}, getenv, t.Output()); err != nil {
		t.Fatalf("migrate: %v", err)
	}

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
