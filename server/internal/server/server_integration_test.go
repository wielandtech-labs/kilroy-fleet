// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build integration

package server

import (
	"context"
	"encoding/json"
	"log/slog"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/postgres"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/clock"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/jobs"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/logs"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/migrate"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/testdb"
)

// running is a server under test, listening on a real port.
type running struct {
	*Server
	url  string
	stop func() error // shuts down and waits
}

func startServer(t *testing.T, pool *pgxpool.Pool, workers ...jobs.Worker) running {
	t.Helper()
	logger := logs.New(t.Output(), slog.LevelInfo)
	client, err := jobs.New(pool, logger, workers...)
	if err != nil {
		t.Fatal(err)
	}
	listener, err := new(net.ListenConfig).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{Pool: pool, Jobs: client, Logger: logger, Clock: clock.System{}, Version: "1.2.3"}

	ctx, cancel := context.WithCancel(context.Background())
	var runErr error
	done := make(chan struct{})
	go func() {
		defer close(done)
		runErr = s.Run(ctx, listener)
	}()
	stop := func() error {
		cancel()
		<-done
		return runErr
	}
	t.Cleanup(func() { _ = stop() })
	return running{s, "http://" + listener.Addr().String(), stop}
}

func get(t *testing.T, url string, body any) int {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	if body != nil {
		if err := json.NewDecoder(res.Body).Decode(body); err != nil {
			t.Fatalf("GET %s: %v", url, err)
		}
	}
	return res.StatusCode
}

func wantNotReady(t *testing.T, url string, reason error) {
	t.Helper()
	var problem api.Problem
	if status := get(t, url+"/readyz", &problem); status != http.StatusServiceUnavailable {
		t.Errorf("GET /readyz = %d, want 503", status)
	}
	if problem.Detail == nil || *problem.Detail != reason.Error() {
		t.Errorf("problem = %+v, want detail %q", problem, reason)
	}
	if status := get(t, url+"/healthz", nil); status != http.StatusOK {
		t.Errorf("GET /healthz = %d, want 200 even when not ready", status)
	}
}

func TestMeta(t *testing.T) {
	t.Parallel()
	s := startServer(t, testdb.New(t))
	if status := get(t, s.url+"/readyz", nil); status != http.StatusOK {
		t.Fatalf("GET /readyz = %d, want 200", status)
	}
	var meta api.Meta
	if status := get(t, s.url+"/api/v1/meta", &meta); status != http.StatusOK {
		t.Fatalf("GET /api/v1/meta = %d, want 200", status)
	}
	want := api.Meta{ServerVersion: "1.2.3", MinimumAppVersion: minimumAppVersion, PublicUrl: s.PublicURL}
	if meta != want {
		t.Errorf("meta without an organization = %+v, want %+v", meta, want)
	}

	newFleet(t, s.Server)
	want.OrganizationName = "Example Freight"
	if get(t, s.url+"/api/v1/meta", &meta); meta != want {
		t.Errorf("meta = %+v, want %+v", meta, want)
	}
}

func TestReadyzFailsWhileMigrationsArePending(t *testing.T) {
	t.Parallel()
	pool := testdb.NewEmpty(t)
	s := startServer(t, testdb.AsApp(t, pool))
	wantNotReady(t, s.url, errMigrationsPending)

	if err := migrate.Up(t.Context(), pool, s.Logger); err != nil {
		t.Fatal(err)
	}
	if status := get(t, s.url+"/readyz", nil); status != http.StatusOK {
		t.Errorf("GET /readyz after migrating = %d, want 200", status)
	}
}

func TestReadyzFailsOncePostgresStops(t *testing.T) {
	t.Parallel()
	// Its own container, because stopping the shared one would break other tests.
	container, err := postgres.Run(t.Context(), testdb.Image, postgres.BasicWaitStrategies())
	testcontainers.CleanupContainer(t, container)
	if err != nil {
		t.Fatalf("start Postgres: %v", err)
	}
	url, err := container.ConnectionString(t.Context(), "sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	pool, err := pgxpool.New(t.Context(), url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	s := startServer(t, pool)
	if err := migrate.Up(t.Context(), pool, s.Logger); err != nil {
		t.Fatal(err)
	}
	if status := get(t, s.url+"/readyz", nil); status != http.StatusOK {
		t.Fatalf("GET /readyz = %d, want 200", status)
	}

	if err := container.Stop(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	wantNotReady(t, s.url, errDatabaseDown)
}

type slowArgs struct{}

func (slowArgs) Kind() string { return "test_slow" }

type slowWorker struct {
	river.WorkerDefaults[slowArgs]
	started, finish, finished chan struct{}
}

func (w *slowWorker) Work(ctx context.Context, _ *river.Job[slowArgs]) error {
	close(w.started)
	select {
	case <-w.finish:
		close(w.finished)
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Starts before the database is migrated, so it also covers jobs waiting for that.
func TestShutdownLetsJobsFinish(t *testing.T) {
	t.Parallel()
	pool := testdb.NewEmpty(t)
	worker := &slowWorker{started: make(chan struct{}), finish: make(chan struct{}), finished: make(chan struct{})}
	s := startServer(t, testdb.AsApp(t, pool), jobs.Work(worker))
	if err := migrate.Up(t.Context(), pool, s.Logger); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Jobs.Insert(t.Context(), slowArgs{}, nil); err != nil {
		t.Fatal(err)
	}
	select {
	case <-worker.started:
	case <-time.After(30 * time.Second):
		t.Fatal("the job did not start")
	}

	stopped := make(chan error, 1)
	go func() { stopped <- s.stop() }()
	select {
	case err := <-stopped:
		t.Fatalf("server stopped while a job was running: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	close(worker.finish)
	if err := <-stopped; err != nil {
		t.Errorf("shutdown: %v", err)
	}
	select {
	case <-worker.finished:
	default:
		t.Error("the job was cut short")
	}
}
