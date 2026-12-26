// SPDX-License-Identifier: AGPL-3.0-or-later

package server

import (
	"context"
	"io"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/jobs"
)

// gate is a clock that blocks its first caller, which here is the request being logged.
type gate struct {
	entered, release chan struct{}
}

func (g *gate) Now() time.Time {
	select {
	case <-g.entered:
	default:
		close(g.entered)
		<-g.release
	}
	return time.Time{}
}

func TestShutdownFinishesOpenRequests(t *testing.T) {
	s := newTestServer(io.Discard)
	g := &gate{entered: make(chan struct{}), release: make(chan struct{})}
	s.Clock = g
	s.Jobs = &jobs.Client{}
	listener, err := new(net.ListenConfig).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	done := make(chan error, 1)
	go func() { done <- s.Run(ctx, listener) }()

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+listener.Addr().String()+"/healthz", nil)
	if err != nil {
		t.Fatal(err)
	}
	status := make(chan int, 1)
	go func() {
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			status <- 0
			return
		}
		_ = res.Body.Close()
		status <- res.StatusCode
	}()

	<-g.entered
	stop()
	select {
	case err := <-done:
		t.Fatalf("server stopped with a request open: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	close(g.release)
	if got := <-status; got != http.StatusOK {
		t.Errorf("open request got status %d, want 200", got)
	}
	if err := <-done; err != nil {
		t.Errorf("shutdown: %v", err)
	}
}
