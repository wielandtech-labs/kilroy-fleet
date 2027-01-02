// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build integration

package server

import (
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/clock"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/jobs"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/metrics"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/testdb"
)

// The numbers have their own address, and the public one does not show them.
func TestMetricsAddress(t *testing.T) {
	t.Parallel()
	pool, logger := testdb.New(t), slog.New(slog.DiscardHandler)
	client, err := jobs.New(pool, logger)
	if err != nil {
		t.Fatal(err)
	}
	listen := func() net.Listener {
		listener, err := new(net.ListenConfig).Listen(t.Context(), "tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		return listener
	}
	public, private := listen(), listen()
	s := &Server{
		Pool: pool, Jobs: client, Logger: logger, Clock: clock.System{}, Version: "1.2.3",
		Metrics: metrics.New(pool, clock.System{}, logger, "1.2.3", nil), MetricsListener: private,
	}
	// Whoever asks this is gone before the database answers, which is no fault of the server.
	gone, leave := context.WithCancel(t.Context())
	leave()
	s.Handler().ServeHTTP(httptest.NewRecorder(), httptest.NewRequestWithContext(gone, http.MethodGet, "/api/v1/meta", nil))

	ctx, stop := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- s.Run(ctx, public) }()

	url := "http://" + public.Addr().String()
	if status := get(t, url+"/metrics", nil); status != http.StatusNotFound {
		t.Errorf("GET /metrics at the public address = %d, want 404", status)
	}
	if status := get(t, url+"/api/v1/sync/reference", nil); status != http.StatusUnauthorized {
		t.Errorf("GET /api/v1/sync/reference = %d, want 401", status)
	}
	if status := get(t, url+"/api/v1/photos/"+uuid.NewString(), nil); status != http.StatusUnauthorized {
		t.Errorf("GET a photo = %d, want 401", status)
	}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+private.Addr().String()+"/metrics", nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	body, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`kilroy_sync_requests_total{code="401",operation="fleet"} 1`,
		`kilroy_other_requests_total{code="499"} 1`,
		`kilroy_other_requests_total{code="500"} 0`,
	} {
		if !strings.Contains(string(body), want) {
			t.Errorf("the metrics lack %s", want)
		}
	}
	if strings.Contains(string(body), `code="401",operation="photo"`) {
		t.Error("showing a photo counts as sync")
	}

	stop()
	if err := <-done; err != nil {
		t.Errorf("the server did not stop cleanly: %v", err)
	}
}
