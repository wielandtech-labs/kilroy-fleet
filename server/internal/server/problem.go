// SPDX-License-Identifier: AGPL-3.0-or-later

package server

import (
	"encoding/json"
	"io"
	"net/http"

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

// internalError logs the error and keeps its text from the client.
func (s *Server) internalError(w http.ResponseWriter, r *http.Request, err error) {
	s.Logger.ErrorContext(r.Context(), "request failed", "error", err)
	writeProblem(w, http.StatusInternalServerError, "internal", "Internal server error", "")
}
