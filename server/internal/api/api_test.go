// SPDX-License-Identifier: AGPL-3.0-or-later

package api_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
)

type stub struct {
	api.StrictServerInterface
	response api.GetMetaResponseObject
}

func (s stub) GetMeta(context.Context, api.GetMetaRequestObject) (api.GetMetaResponseObject, error) {
	return s.response, nil
}

func TestGetMeta(t *testing.T) {
	tests := []struct {
		name              string
		response          api.GetMetaResponseObject
		status            int
		contentType, body string
	}{
		{
			"success",
			api.GetMeta200JSONResponse{ServerVersion: "1.4.0", OrganizationName: "Example Freight", MinimumAppVersion: "1.2.0", PublicUrl: "https://kilroy.example.com"},
			http.StatusOK, "application/json",
			`{"minimum_app_version":"1.2.0","organization_name":"Example Freight","public_url":"https://kilroy.example.com","server_version":"1.4.0","work_accounts":false}`,
		},
		{
			"error",
			api.GetMetadefaultApplicationProblemPlusJSONResponse{
				StatusCode: http.StatusServiceUnavailable,
				Body:       api.Problem{Title: "Not ready", Status: http.StatusServiceUnavailable, Code: "not_ready"},
			},
			http.StatusServiceUnavailable, "application/problem+json",
			`{"code":"not_ready","status":503,"title":"Not ready"}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			handler := api.Handler(api.NewStrictHandler(stub{response: tt.response}, nil))
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/v1/meta", nil))

			if rec.Code != tt.status {
				t.Errorf("status = %d, want %d", rec.Code, tt.status)
			}
			if got := rec.Header().Get("Content-Type"); got != tt.contentType {
				t.Errorf("content type = %q, want %q", got, tt.contentType)
			}
			if got := strings.TrimSpace(rec.Body.String()); got != tt.body {
				t.Errorf("body = %s, want %s", got, tt.body)
			}
		})
	}
}
