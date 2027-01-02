// SPDX-License-Identifier: AGPL-3.0-or-later

package server

import (
	"errors"
	"log/slog"
	"net/http"
	"runtime/debug"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/google/uuid"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/logs"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/taghelp"
)

// logRequests gives each request an ID, which its response and log lines carry, and logs
// how it went. It leaves out the query, which can hold secrets such as tag codes.
func (s *Server) logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := s.Clock.Now()
		id := uuid.Must(uuid.NewV7()).String()
		ctx := logs.WithRequestID(r.Context(), id)
		w.Header().Set("X-Request-Id", id)
		wrapped := middleware.NewWrapResponseWriter(w, r.ProtoMajor)

		defer func() {
			if route := chi.RouteContext(r.Context()); s.Metrics != nil && route != nil {
				s.Metrics.Request(r.Method+" "+route.RoutePattern(), wrapped.Status(), r.Context().Err() != nil)
			}
			level := slog.LevelInfo
			if r.URL.Path == "/healthz" || r.URL.Path == "/readyz" {
				level = slog.LevelDebug // polled every few seconds
			}
			s.Logger.Log(ctx, level, "request",
				"method", r.Method,
				"path", taghelp.LogPath(r.URL.Path),
				"status", wrapped.Status(),
				"bytes", wrapped.BytesWritten(),
				"duration_ms", s.Clock.Now().Sub(start).Milliseconds(),
			)
		}()
		next.ServeHTTP(wrapped, r.WithContext(ctx))
	})
}

// securityHeaders limits what a browser does with any answer, errors too. The dashboard and
// the tag page replace the policy with their own. This one is for answers that are not pages.
// It allows nothing but styles, which browsers put around a photo that has a tab to itself.
func (s *Server) securityHeaders(next http.Handler) http.Handler {
	https := strings.HasPrefix(s.PublicURL, "https://")
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; "+
			"base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
		h.Set("X-Frame-Options", "DENY") // for browsers that do not know frame-ancestors
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer") // addresses can hold one-time codes
		if https {
			// Without includeSubDomains, because Kilroy does not know what else runs there.
			h.Set("Strict-Transport-Security", "max-age=31536000")
		}
		next.ServeHTTP(w, r)
	})
}

// recoverPanics turns a panic into a logged 500 response.
func (s *Server) recoverPanics(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			reason := recover()
			if reason == nil {
				return
			}
			if err, ok := reason.(error); ok && errors.Is(err, http.ErrAbortHandler) {
				panic(reason) // the standard way to drop a connection
			}
			s.Logger.ErrorContext(r.Context(), "panic", "reason", reason, "stack", string(debug.Stack()))
			if ww, ok := w.(middleware.WrapResponseWriter); ok && ww.Status() != 0 {
				panic(http.ErrAbortHandler) // too late to send an error, so do not pretend it worked
			}
			writeProblem(w, http.StatusInternalServerError, "internal", "Internal server error", "")
		}()
		next.ServeHTTP(w, r)
	})
}
