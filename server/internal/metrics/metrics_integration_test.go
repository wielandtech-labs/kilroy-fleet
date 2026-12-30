// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build integration

package metrics_test

import (
	"errors"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/riverqueue/river"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/clock"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/metrics"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/testdb"
)

func TestMetrics(t *testing.T) {
	t.Parallel()
	pool := testdb.New(t)
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	m := metrics.New(pool, clock.NewFake(now), slog.New(slog.DiscardHandler), "1.2.3")

	_, err := pool.Exec(t.Context(), `INSERT INTO river_job (kind, args, queue, state, scheduled_at, finalized_at) VALUES
		('a', '{}', 'webhooks', 'available', $1::timestamptz - interval '90 seconds', NULL),
		('a', '{}', 'webhooks', 'available', $1::timestamptz - interval '5 seconds', NULL),
		('a', '{}', 'webhooks', 'retryable', $1::timestamptz + interval '1 hour', NULL),
		('a', '{}', 'default', 'discarded', $1, $1), ('a', '{}', 'default', 'completed', $1, $1)`, now)
	if err != nil {
		t.Fatal(err)
	}
	m.Request("PUT /api/v1/inspections/{inspection_id}", 201)
	m.Request("PUT /api/v1/inspections/{inspection_id}", 500)
	m.Request("GET /api/v1/users", 500) // not part of the sync
	m.Job("missed_inspections", nil)
	m.Job("send_email", errors.New("refused"))
	m.Job("send_email", river.JobSnooze(time.Minute)) // it has not run

	scrape := func() string {
		answer := httptest.NewRecorder()
		m.Handler().ServeHTTP(answer, httptest.NewRequestWithContext(t.Context(), "GET", "/metrics", nil))
		return answer.Body.String()
	}
	wantLines(t, scrape(),
		`kilroy_build_info{version="1.2.3"} 1`,
		`kilroy_database_up 1`,
		`kilroy_expected_inspections_overdue 0`,
		`kilroy_jobs{queue="webhooks",state="available"} 2`,
		`kilroy_jobs{queue="webhooks",state="retryable"} 1`,
		`kilroy_jobs{queue="default",state="discarded"} 1`,
		`kilroy_jobs_oldest_available_seconds{queue="webhooks"} 90`,
		`kilroy_sync_requests_total{code="201",operation="inspection"} 1`,
		`kilroy_sync_requests_total{code="500",operation="inspection"} 1`,
		`kilroy_sync_requests_total{code="500",operation="photo"} 0`,
		`kilroy_job_runs_total{kind="missed_inspections",result="ok"} 1`,
		`kilroy_job_runs_total{kind="send_email",result="failed"} 1`,
		`kilroy_job_last_success_timestamp_seconds{kind="missed_inspections"} 1.798632e+09`,
	)

	// Without the database, the rest is still there.
	pool.Close()
	wantLines(t, scrape(), `kilroy_database_up 0`, `kilroy_sync_requests_total{code="201",operation="inspection"} 1`)
}

func wantLines(t *testing.T, got string, want ...string) {
	t.Helper()
	for _, line := range want {
		if !strings.Contains("\n"+got, "\n"+line+"\n") {
			t.Errorf("missing: %s", line)
		}
	}
	if t.Failed() {
		for line := range strings.Lines(got) {
			if strings.HasPrefix(line, "kilroy_") {
				t.Log(line)
			}
		}
	}
}
