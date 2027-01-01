// SPDX-License-Identifier: AGPL-3.0-or-later

// Package server is the HTTP server: routes, middleware, health checks and shutdown.
package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/auth"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/clock"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/jobs"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/metrics"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/photos/storage"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/tagcrypto"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/taghelp"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/webhooks"
)

// shutdownTimeout is how long open requests get to finish. Docker kills a container 10
// seconds after asking it to stop.
const shutdownTimeout = 8 * time.Second

// Server holds what the handlers need.
type Server struct {
	Pool      *pgxpool.Pool
	Jobs      *jobs.Client
	Logger    *slog.Logger
	Clock     clock.Clock
	Version   string
	PublicURL string // the address people open, without a slash at the end

	// TagKeys check the codes of secure tags.
	TagKeys tagcrypto.MasterKeys

	// Photos holds the content of photos.
	Photos storage.Storage

	// TrustedProxies are the networks of reverse proxies, whose X-Forwarded-For header is
	// believed.
	TrustedProxies []netip.Prefix

	// Email says whether there is a mail server for alerts.
	Email bool

	// WebhookNetwork decides where webhooks may lead.
	WebhookNetwork webhooks.Network

	// Providers are where people sign in with a work account.
	Providers *auth.Providers

	// Metrics count requests, if there are any. MetricsListener is where Prometheus reads them.
	// It is apart from the API, because the numbers are not for everyone.
	Metrics         *metrics.Metrics
	MetricsListener net.Listener

	// Dashboard answers every GET outside the API that no other route does. Without one,
	// those get 404.
	Dashboard http.Handler

	limits auth.Limits
}

var _ api.StrictServerInterface = (*Server)(nil)

// Handler returns every route the server answers.
func (s *Server) Handler() http.Handler {
	r := chi.NewRouter()
	r.Use(s.logRequests, s.securityHeaders, s.recoverPanics, s.clientIP())
	r.NotFound(func(w http.ResponseWriter, req *http.Request) {
		if s.Dashboard != nil && isRead(req) && !isAPI(req) {
			s.Dashboard.ServeHTTP(w, req)
			return
		}
		writeProblem(w, http.StatusNotFound, "not_found", "Not found", "")
	})
	r.MethodNotAllowed(func(w http.ResponseWriter, req *http.Request) {
		for _, method := range []string{"GET", "POST", "PUT", "PATCH", "DELETE"} {
			if r.Match(chi.NewRouteContext(), method, req.URL.Path) {
				w.Header().Add("Allow", method)
			}
		}
		writeProblem(w, http.StatusMethodNotAllowed, "method_not_allowed", "Method not allowed", "")
	})

	r.Get("/healthz", func(w http.ResponseWriter, _ *http.Request) { writeText(w, "ok") })
	r.Get("/readyz", s.readyz)
	r.Get("/t/{public_id}", taghelp.ServeHTTP)
	r.Head("/t/{public_id}", taghelp.ServeHTTP)

	strict := api.NewStrictHandlerWithOptions(s, nil, api.StrictHTTPServerOptions{
		RequestErrorHandlerFunc:  badRequest,
		ResponseErrorHandlerFunc: s.failed,
	})
	return api.HandlerWithOptions(strict, api.ChiServerOptions{
		BaseRouter:       r,
		Middlewares:      []api.MiddlewareFunc{s.authorize},
		ErrorHandlerFunc: badRequest,
	})
}

func isRead(r *http.Request) bool { return r.Method == http.MethodGet || r.Method == http.MethodHead }

func isAPI(r *http.Request) bool {
	return r.URL.Path == "/api" || strings.HasPrefix(r.URL.Path, "/api/")
}

// clientIP finds the address a request came from, which limits sign-in attempts.
func (s *Server) clientIP() func(http.Handler) http.Handler {
	if len(s.TrustedProxies) == 0 {
		return middleware.ClientIPFromRemoteAddr
	}
	prefixes := make([]string, len(s.TrustedProxies))
	for i, p := range s.TrustedProxies {
		prefixes[i] = p.String()
	}
	return middleware.ClientIPFromXFF(prefixes...)
}

// Run answers requests on listener and works background jobs until ctx is done, then
// lets both finish what they started.
func (s *Server) Run(ctx context.Context, listener net.Listener) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	srv := &http.Server{
		Handler:           s.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
		ErrorLog:          slog.NewLogLogger(s.Logger.Handler(), slog.LevelWarn),
	}

	var background sync.WaitGroup
	var jobsErr error
	background.Go(func() { jobsErr = s.Jobs.Run(ctx, s.ready) })

	if s.Metrics != nil && s.MetricsListener != nil {
		mux := http.NewServeMux()
		mux.Handle("GET /metrics", s.Metrics.Handler())
		metricsServer := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second, ErrorLog: srv.ErrorLog}
		background.Go(func() {
			if err := metricsServer.Serve(s.MetricsListener); !errors.Is(err, http.ErrServerClosed) {
				s.Logger.ErrorContext(ctx, "metrics stopped", "error", err)
			}
		})
		defer context.AfterFunc(ctx, func() { _ = metricsServer.Close() })()
	}

	failed := make(chan error, 1)
	go func() { failed <- srv.Serve(listener) }()
	s.Logger.InfoContext(ctx, "listening", "address", listener.Addr().String(), "version", s.Version)

	var httpErr error
	select {
	case httpErr = <-failed:
		cancel()
	case <-ctx.Done():
		s.Logger.InfoContext(ctx, "shutting down")
		shutdownCtx, stop := context.WithTimeout(context.WithoutCancel(ctx), shutdownTimeout)
		defer stop()
		if err := srv.Shutdown(shutdownCtx); err != nil {
			_ = srv.Close()
			httpErr = fmt.Errorf("finish open requests: %w", err)
		}
	}
	background.Wait()
	return errors.Join(httpErr, jobsErr)
}
