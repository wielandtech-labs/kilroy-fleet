// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build integration

package metrics_test

import (
	"errors"
	"log/slog"
	"net/http/httptest"
	"os"
	"regexp"
	"strconv"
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
	m := metrics.New(pool, clock.NewFake(now), slog.New(slog.DiscardHandler), "1.2.3", map[string]string{"photos": t.TempDir(), "lost": "/does/not/exist"})

	_, err := pool.Exec(t.Context(), `INSERT INTO river_job (kind, args, queue, state, scheduled_at, finalized_at) VALUES
		('a', '{}', 'webhooks', 'available', $1::timestamptz - interval '90 seconds', NULL),
		('a', '{}', 'webhooks', 'available', $1::timestamptz - interval '5 seconds', NULL),
		('a', '{}', 'webhooks', 'retryable', $1::timestamptz + interval '1 hour', NULL),
		('a', '{}', 'default', 'discarded', $1, $1), ('a', '{}', 'default', 'discarded', $1, $1::timestamptz - interval '1 day'), ('a', '{}', 'default', 'completed', $1, $1)`, now)
	if err != nil {
		t.Fatal(err)
	}
	m.Request("PUT /api/v1/inspections/{inspection_id}", 201, false)
	m.Request("PUT /api/v1/inspections/{inspection_id}", 500, false)
	m.Request("PUT /api/v1/photos/{photo_id}", 500, true)
	m.Request("GET /api/v1/users", 500, false) // not part of the sync
	m.Request("GET /api/v1/users", 500, true)
	m.Request("GET /api/v1/users", 200, true)
	m.Request("GET /readyz", 503, false)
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
		`kilroy_jobs{queue="default",state="discarded"} 2`,
		`kilroy_jobs_oldest_available_seconds{queue="webhooks"} 90`,
		`kilroy_sync_requests_total{code="201",operation="inspection"} 1`,
		`kilroy_sync_requests_total{code="500",operation="inspection"} 1`,
		`kilroy_sync_requests_total{code="500",operation="photo"} 0`,
		`kilroy_sync_requests_total{code="499",operation="photo"} 1`,
		`kilroy_other_requests_total{code="500"} 1`,
		`kilroy_other_requests_total{code="499"} 1`,
		`kilroy_other_requests_total{code="200"} 1`,
		`kilroy_job_last_discarded_timestamp_seconds{kind="a"} 1.798632e+09`,
		`kilroy_backup_last_saved_timestamp_seconds 0`,
		`kilroy_job_runs_total{kind="missed_inspections",result="ok"} 1`,
		`kilroy_job_runs_total{kind="send_email",result="failed"} 1`,
		`kilroy_job_last_success_timestamp_seconds{kind="missed_inspections"} 1.798632e+09`,
	)

	if text := scrape(); strings.Contains(text, `code="503"`) || strings.Contains(text, `folder="lost"`) {
		t.Error("a health check or an unknown disk counts")
	}
	free, size := value(t, scrape(), `kilroy_disk_free_bytes{folder="photos"}`), value(t, scrape(), `kilroy_disk_size_bytes{folder="photos"}`)
	if free <= 0 || size < free {
		t.Errorf("%v of %v bytes are free", free, size)
	}

	// A backup counts once it is saved, for 30 days.
	log := func(action, ago string) {
		_, err := pool.Exec(t.Context(), `INSERT INTO audit_entries (id, org_id, at, actor_kind, action, target_kind, target_id)
			SELECT gen_random_uuid(), id, $1::timestamptz - $2::text::interval, 'command_line', $3, 'org', id FROM orgs`, now, ago, action)
		if err != nil {
			t.Fatal(err)
		}
	}
	if _, err := pool.Exec(t.Context(), "INSERT INTO orgs (id, name, created_at) VALUES (gen_random_uuid(), 'A', now()), (gen_random_uuid(), 'B', now())"); err != nil {
		t.Fatal(err)
	}
	log("backup.saved", "31 days")
	log("backup.created", "1 hour")
	wantLines(t, scrape(), `kilroy_backup_last_saved_timestamp_seconds 0`)
	log("backup.saved", "29 days")
	log("backup.saved", "0")
	log("backup.saved", "2 days")
	wantLines(t, scrape(), `kilroy_backup_last_saved_timestamp_seconds 1.798632e+09`)

	// An alert about a number that does not exist would never start.
	rules, err := os.ReadFile("../../../deploy/alerts.yaml")
	if err != nil {
		t.Fatal(err)
	}
	m.Job("expected_inspections", nil)
	for _, name := range regexp.MustCompile(`kilroy_\w+`).FindAllString(string(rules), -1) {
		if !strings.Contains(scrape(), "\n"+name+"{") && !strings.Contains(scrape(), "\n"+name+" ") {
			t.Errorf("alerts.yaml uses %s, which is no metric", name)
		}
	}

	// Without the database, the rest is still there.
	pool.Close()
	wantLines(t, scrape(), `kilroy_database_up 0`, `kilroy_sync_requests_total{code="201",operation="inspection"} 1`)
}

func value(t *testing.T, text, name string) float64 {
	t.Helper()
	_, rest, _ := strings.Cut(text, "\n"+name+" ")
	number, _, _ := strings.Cut(rest, "\n")
	v, err := strconv.ParseFloat(number, 64)
	if err != nil {
		t.Errorf("%s: %v", name, err)
	}
	return v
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
