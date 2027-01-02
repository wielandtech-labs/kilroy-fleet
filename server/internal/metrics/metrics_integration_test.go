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
	_, err = pool.Exec(t.Context(), `WITH org AS (INSERT INTO orgs (id, name, created_at) VALUES (gen_random_uuid(), 'Example', $1) RETURNING id),
		person AS (INSERT INTO users (id, org_id, name, email, created_at) SELECT gen_random_uuid(), id, 'Sam', 'sam@example.com', $1 FROM org RETURNING id, org_id),
		phone AS (INSERT INTO phones (id, org_id, name, app_version, platform, reported_by, reported_at)
			SELECT gen_random_uuid(), org_id, 'Phone', '1', 'android', id, $1 FROM person RETURNING id, org_id, reported_by),
		crash AS (INSERT INTO crash_reports (id, org_id, source, version, platform, message, stack, happened_at, received_at, user_id)
			SELECT gen_random_uuid(), org_id, 'app', '1', 'android', 'x', '', $1, $1::timestamptz - age, id FROM person, unnest('{1 hour,25 hours}'::interval[]) age)
		INSERT INTO phone_unsent (org_id, phone_id, report_id, kind, driver_id, unit_number, signed_at, photo_ids, refusal)
			SELECT org_id, id, gen_random_uuid(), 'inspection', reported_by, 'T-1', $1::timestamptz - interval '2 hours', '{}', refusal
			FROM phone, unnest(ARRAY[NULL, NULL, 'invalid']) refusal`, now)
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
		`kilroy_phone_reports_held{state="waiting"} 2`,
		`kilroy_phone_reports_held{state="refused"} 1`,
		`kilroy_phone_reports_held_oldest_seconds 7200`,
		`kilroy_crash_reports_last_day{source="app"} 1`,
		`kilroy_crash_reports_last_day{source="dashboard"} 0`,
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
