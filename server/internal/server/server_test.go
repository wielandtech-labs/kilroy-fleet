// SPDX-License-Identifier: AGPL-3.0-or-later

package server

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/clock"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/logs"
)

func newTestServer(out io.Writer) *Server {
	return &Server{
		Logger:    logs.New(out, slog.LevelDebug),
		Clock:     clock.NewFake(time.Date(2026, 12, 26, 8, 0, 0, 0, time.UTC)),
		Version:   "1.2.3",
		PublicURL: "https://kilroy.example.com",
	}
}

func do(t *testing.T, h http.Handler, method, target string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), method, target, nil))
	return rec
}

func wantProblem(t *testing.T, rec *httptest.ResponseRecorder, status int, code string) api.Problem {
	t.Helper()
	if got := rec.Header().Get("Content-Type"); got != "application/problem+json" {
		t.Errorf("content type = %q", got)
	}
	var problem api.Problem
	if err := json.Unmarshal(rec.Body.Bytes(), &problem); err != nil {
		t.Fatalf("body is not a problem: %v", err)
	}
	if rec.Code != status || problem.Status != status || problem.Code != code {
		t.Errorf("status %d with problem %+v, want %d %s", rec.Code, problem, status, code)
	}
	return problem
}

func TestRoutes(t *testing.T) {
	h := newTestServer(io.Discard).Handler()
	if rec := do(t, h, http.MethodGet, "/healthz"); rec.Code != http.StatusOK {
		t.Errorf("GET /healthz = %d, want 200", rec.Code)
	}
	wantProblem(t, do(t, h, http.MethodGet, "/api/v1/missing"), http.StatusNotFound, "not_found")

	rec := do(t, h, http.MethodPost, "/api/v1/meta")
	wantProblem(t, rec, http.StatusMethodNotAllowed, "method_not_allowed")
	if got := rec.Header().Get("Allow"); got != "GET" {
		t.Errorf("Allow = %q, want GET", got)
	}
}

// The dashboard gets the addresses that people open, and never hides an API error.
func TestDashboardRoutes(t *testing.T) {
	s := newTestServer(io.Discard)
	s.Dashboard = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { writeText(w, "dashboard") })
	h := s.Handler()
	for _, path := range []string{"/", "/vehicles/1", "/reset-password", "/apiary"} {
		if rec := do(t, h, http.MethodGet, path); rec.Code != http.StatusOK || rec.Body.String() != "dashboard\n" {
			t.Errorf("GET %s = %d %q, want the dashboard", path, rec.Code, rec.Body)
		}
	}
	if rec := do(t, h, http.MethodGet, "/healthz"); rec.Body.String() != "ok\n" {
		t.Errorf("GET /healthz = %q", rec.Body)
	}
	for _, path := range []string{"/api", "/api/v1/missing"} {
		wantProblem(t, do(t, h, http.MethodGet, path), http.StatusNotFound, "not_found")
	}
	wantProblem(t, do(t, h, http.MethodPost, "/vehicles"), http.StatusNotFound, "not_found")
	wantProblem(t, do(t, h, http.MethodGet, "/api/v1/password"), http.StatusMethodNotAllowed, "method_not_allowed")
}

// Everyone can open a tag's address, so it must not say which tags exist or where they are.
func TestTagHelpPage(t *testing.T) {
	var out bytes.Buffer
	s := newTestServer(&out) // has no database, so the page cannot read or record anything
	s.Dashboard = http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("the dashboard answered") })
	h := s.Handler()
	const id = "aebagbafaydqqcikbmga2dqpca"
	first := do(t, h, http.MethodGet, "/t/"+id+"?u=04DE5F1EACC040&n=00003D&c=94EED9EE65337086")
	other := do(t, h, http.MethodGet, "/t/nothing")
	if first.Code != http.StatusOK || !strings.Contains(first.Body.String(), "vehicle inspection tag") {
		t.Errorf("GET = %d %s", first.Code, first.Body)
	}
	if first.Body.String() != other.Body.String() || first.Code != other.Code {
		t.Error("the page differs between two addresses")
	}
	if rec := do(t, h, http.MethodHead, "/t/"+id); rec.Code != http.StatusOK {
		t.Errorf("HEAD = %d, want 200", rec.Code)
	}
	if log := out.String(); strings.Contains(log, id) || strings.Contains(log, "04DE5F") {
		t.Errorf("the log says which tag was opened: %s", log)
	}
}

func TestRequestLog(t *testing.T) {
	var out bytes.Buffer
	rec := do(t, newTestServer(&out).Handler(), http.MethodGet, "/missing?c=secret")

	var line map[string]any
	if err := json.Unmarshal(out.Bytes(), &line); err != nil {
		t.Fatalf("log is not one JSON line: %v\n%s", err, out.String())
	}
	id := rec.Header().Get("X-Request-Id")
	if id == "" || line["request_id"] != id {
		t.Errorf("request ID: header %q, log %v", id, line["request_id"])
	}
	if line["path"] != "/missing" || line["status"] != float64(http.StatusNotFound) {
		t.Errorf("line = %v", line)
	}
	if strings.Contains(out.String(), "secret") {
		t.Errorf("log shows the query: %s", out.String())
	}
}

func TestPanicBecomes500(t *testing.T) {
	var out bytes.Buffer
	s := newTestServer(&out)
	h := s.logRequests(s.recoverPanics(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic("boom")
	})))
	rec := do(t, h, http.MethodGet, "/")
	wantProblem(t, rec, http.StatusInternalServerError, "internal")
	if strings.Contains(rec.Body.String(), "boom") {
		t.Errorf("response shows the panic: %s", rec.Body.String())
	}
	if !strings.Contains(out.String(), "boom") || !strings.Contains(out.String(), `"status":500`) {
		t.Errorf("log lacks the panic or the status: %s", out.String())
	}
}

func TestReadyzFailsWhenPostgresIsDown(t *testing.T) {
	// Nothing listens on port 1.
	pool, err := pgxpool.New(t.Context(), "postgres://kilroy:hunter2@127.0.0.1:1/kilroy")
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	s := newTestServer(io.Discard)
	s.Pool = pool

	rec := do(t, s.Handler(), http.MethodGet, "/readyz")
	problem := wantProblem(t, rec, http.StatusServiceUnavailable, "not_ready")
	if problem.Detail == nil || *problem.Detail != errDatabaseDown.Error() {
		t.Errorf("detail = %v, want only %q", problem.Detail, errDatabaseDown)
	}
}
