// SPDX-License-Identifier: AGPL-3.0-or-later

// Package metrics tells Prometheus how the server is doing. The numbers say nothing about single
// people, vehicles or inspections.
package metrics

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"github.com/riverqueue/river"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/clock"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/db"
)

// queryTimeout is less than the 10 seconds that Prometheus waits for an answer.
const queryTimeout = 5 * time.Second

// backupsSince is how far back the metrics look for the last backup.
const backupsSince = 30 * 24 * time.Hour

// statusClientGone is what the metrics call an answer that failed because the client had closed
// the connection, as phones without a signal do. It is no fault of the server.
const statusClientGone = 499

// syncOperations are the requests with which the app sends its work and gets the fleet.
var syncOperations = map[string]string{
	"GET /api/v1/sync/reference":                    "fleet",
	"PUT /api/v1/inspections/{inspection_id}":       "inspection",
	"PUT /api/v1/photos/{photo_id}":                 "photo",
	"PUT /api/v1/report-reviews/{report_review_id}": "review",
}

// healthChecks fail on purpose while the server is not ready, so they do not count.
var healthChecks = map[string]bool{"GET /healthz": true, "GET /readyz": true}

// Metrics counts what this process does. What concerns every server, it reads from the database
// when Prometheus asks.
type Metrics struct {
	registry    *prometheus.Registry
	clock       clock.Clock
	sync        *prometheus.CounterVec
	requests    *prometheus.CounterVec
	jobs        *prometheus.CounterVec
	lastSuccess *prometheus.GaugeVec
}

// New returns the metrics of a server. Folders has the folders on whose disks the server needs
// space, by the name that their metrics have.
func New(pool *pgxpool.Pool, c clock.Clock, logger *slog.Logger, version string, folders map[string]string) *Metrics {
	m := &Metrics{
		registry: prometheus.NewRegistry(),
		clock:    c,
		sync: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "kilroy_sync_requests_total",
			Help: "Requests with which phones send their work (inspection, photo, review) or get the fleet, by HTTP status.",
		}, []string{"operation", "code"}),
		requests: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "kilroy_other_requests_total",
			Help: "All other requests, from the dashboard and the app, by HTTP status.",
		}, []string{"code"}),
		jobs: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "kilroy_job_runs_total",
			Help: "Finished runs of background jobs. A failed one may be tried again.",
		}, []string{"kind", "result"}),
		lastSuccess: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "kilroy_job_last_success_timestamp_seconds",
			Help: "When this server last finished a job of this kind without an error.",
		}, []string{"kind"}),
	}
	for operation := range syncNames() { // so that the first error is an increase from zero
		m.sync.WithLabelValues(operation, "500")
	}
	m.requests.WithLabelValues("500")
	build := prometheus.NewGaugeVec(prometheus.GaugeOpts{Name: "kilroy_build_info", Help: "Always 1. The label has the version."}, []string{"version"})
	build.WithLabelValues(version).Set(1)
	m.registry.MustRegister(m.sync, m.requests, m.jobs, m.lastSuccess, build,
		database{pool: pool, clock: c, logger: logger}, disks{folders: folders, logger: logger},
		collectors.NewGoCollector(), collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}))
	return m
}

func syncNames() map[string]bool {
	names := map[string]bool{}
	for _, name := range syncOperations {
		names[name] = true
	}
	return names
}

// Handler answers Prometheus.
func (m *Metrics) Handler() http.Handler {
	return promhttp.HandlerFor(m.registry, promhttp.HandlerOpts{})
}

// Request counts the answer to a request. The operation is the method and the route, such as
// "PUT /api/v1/photos/{photo_id}". clientGone says that nobody waited for the answer any more.
func (m *Metrics) Request(operation string, status int, clientGone bool) {
	if clientGone && status >= http.StatusInternalServerError {
		status = statusClientGone
	}
	code := strconv.Itoa(status)
	if name, ok := syncOperations[operation]; ok {
		m.sync.WithLabelValues(name, code).Inc()
	} else if !healthChecks[operation] {
		m.requests.WithLabelValues(code).Inc()
	}
}

// Job counts one run of a job.
func (m *Metrics) Job(kind string, err error) {
	if _, ok := errors.AsType[*river.JobSnoozeError](err); ok {
		return // it has not run yet
	}
	if err != nil {
		m.jobs.WithLabelValues(kind, "failed").Inc()
		return
	}
	m.jobs.WithLabelValues(kind, "ok").Inc()
	m.lastSuccess.WithLabelValues(kind).Set(float64(m.clock.Now().Unix()))
}

var (
	databaseUp = prometheus.NewDesc("kilroy_database_up", "Whether the numbers from the database could be read.", nil, nil)
	jobsNow    = prometheus.NewDesc("kilroy_jobs", "Background jobs that are not finished, and those that failed for good (discarded).", []string{"queue", "state"}, nil)
	oldestJob  = prometheus.NewDesc("kilroy_jobs_oldest_available_seconds", "How long the oldest job that is ready to start has waited.", []string{"queue"}, nil)
	jobFailed  = prometheus.NewDesc("kilroy_job_last_discarded_timestamp_seconds", "When a job of this kind last failed for good. There is no value if none did in the last week.", []string{"kind"}, nil)
	lastBackup = prometheus.NewDesc("kilroy_backup_last_saved_timestamp_seconds", "When a backup was last saved, or 0 if none was in the last 30 days.", nil, nil)
	overdue    = prometheus.NewDesc("kilroy_expected_inspections_overdue", "Expected inspections that should be marked as missed by now. The job runs every minute, so this is near zero while it works.", nil, nil)
)

// database reads numbers that every server shares.
type database struct {
	pool   *pgxpool.Pool
	clock  clock.Clock
	logger *slog.Logger
}

func (database) Describe(ch chan<- *prometheus.Desc) {
	for _, desc := range []*prometheus.Desc{databaseUp, jobsNow, oldestJob, jobFailed, lastBackup, overdue} {
		ch <- desc
	}
}

func (d database) Collect(ch chan<- prometheus.Metric) {
	gauge := func(desc *prometheus.Desc, value float64, labels ...string) {
		ch <- prometheus.MustNewConstMetric(desc, prometheus.GaugeValue, value, labels...)
	}
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()
	q, now := db.New(d.pool), d.clock.Now()
	jobs, err := q.CountWaitingJobs(ctx)
	var late int64
	if err == nil {
		late, err = q.CountOverdueExpectations(ctx, now)
	}
	var failed []db.ListFailedJobKindsRow
	if err == nil {
		failed, err = q.ListFailedJobKinds(ctx)
	}
	var saved time.Time
	if err == nil {
		saved, err = q.GetLastSavedBackup(ctx, now.Add(-backupsSince))
	}
	if err != nil {
		d.logger.WarnContext(ctx, "metrics cannot be read from the database", "error", err)
		gauge(databaseUp, 0)
		return
	}
	gauge(databaseUp, 1)
	gauge(overdue, float64(late))
	gauge(lastBackup, float64(saved.Unix()))
	for _, row := range failed {
		gauge(jobFailed, float64(row.FailedAt.Unix()), row.Kind)
	}
	for _, row := range jobs {
		gauge(jobsNow, float64(row.Jobs), row.Queue, row.State)
		if row.State == "available" {
			gauge(oldestJob, max(0, now.Sub(row.Oldest).Seconds()), row.Queue)
		}
	}
}
