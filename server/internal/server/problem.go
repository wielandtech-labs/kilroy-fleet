// SPDX-License-Identifier: AGPL-3.0-or-later

package server

import (
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"strconv"
	"time"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
)

// writeProblem sends an error in the shape that every API error has. An empty detail is
// left out.
func writeProblem(w http.ResponseWriter, status int, code, title, detail string) {
	problem := api.Problem{Status: status, Code: code, Title: title}
	if detail != "" {
		problem.Detail = &detail
	}
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(problem)
}

func writeText(w http.ResponseWriter, text string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = io.WriteString(w, text+"\n")
}

func badRequest(w http.ResponseWriter, _ *http.Request, err error) {
	writeProblem(w, http.StatusBadRequest, "bad_request", "Bad request", err.Error())
}

// problemError is an error that the client is told about. Handlers return one for
// anything other than success.
type problemError struct {
	status              int
	code, title, detail string
	retryAfter          time.Duration // sent if it is not zero
}

func (e *problemError) Error() string { return e.code + ": " + e.detail }

// failed sends the error a handler returned. It logs any that is not a problemError and
// keeps its text from the client.
func (s *Server) failed(w http.ResponseWriter, r *http.Request, err error) {
	if p, ok := errors.AsType[*problemError](err); ok {
		if p.retryAfter > 0 {
			w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(p.retryAfter.Seconds()))))
		}
		writeProblem(w, p.status, p.code, p.title, p.detail)
		return
	}
	s.Logger.ErrorContext(r.Context(), "request failed", "error", err)
	writeProblem(w, http.StatusInternalServerError, "internal", "Internal server error", "")
}
