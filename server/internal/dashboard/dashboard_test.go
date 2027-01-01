// SPDX-License-Identifier: AGPL-3.0-or-later

package dashboard

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

const (
	page   = "<!doctype html><title>Kilroy Fleet</title>"
	script = "console.log('hello')"
)

func built(t *testing.T) http.Handler {
	t.Helper()
	h, err := Handler(fstest.MapFS{
		"index.html":           {Data: []byte(page)},
		"icon.svg":             {Data: []byte("<svg/>")},
		"assets/index-a1b2.js": {Data: []byte(script)},
	})
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func get(t *testing.T, h http.Handler, target, etag string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, target, nil)
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestFiles(t *testing.T) {
	const (
		check   = "no-cache"
		forever = "public, max-age=31536000, immutable"
	)
	h := built(t)
	for _, tt := range []struct{ target, body, contentType, cache string }{
		{"/", page, "text/html; charset=utf-8", check},
		{"/index.html", page, "text/html; charset=utf-8", check},
		{"/vehicles/01932c07?tab=history", page, "text/html; charset=utf-8", check}, // a deep link
		{"/icon.svg", "<svg/>", "image/svg+xml", check},
		{"/assets/index-a1b2.js", script, "text/javascript; charset=utf-8", forever},
	} {
		rec := get(t, h, tt.target, "")
		if rec.Code != http.StatusOK || rec.Body.String() != tt.body {
			t.Errorf("GET %s = %d %q, want 200 %q", tt.target, rec.Code, rec.Body, tt.body)
		}
		if got := rec.Header().Get("Content-Type"); got != tt.contentType {
			t.Errorf("GET %s: content type = %q, want %q", tt.target, got, tt.contentType)
		}
		if got := rec.Header().Get("Cache-Control"); got != tt.cache {
			t.Errorf("GET %s: cache control = %q, want %q", tt.target, got, tt.cache)
		}
		if !strings.Contains(rec.Header().Get("Content-Security-Policy"), "script-src 'self';") {
			t.Errorf("GET %s has no content security policy", tt.target)
		}
		if again := get(t, h, tt.target, rec.Header().Get("ETag")); again.Code != http.StatusNotModified {
			t.Errorf("GET %s with its ETag = %d, want 304", tt.target, again.Code)
		}
	}
}

// A page from before an upgrade asks for files that are gone. It must not get HTML in
// their place, or keep the answer.
func TestMissingAsset(t *testing.T) {
	rec := get(t, built(t), "/assets/index-old.js", "")
	if rec.Code != http.StatusNotFound || rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("status %d, cache control %q", rec.Code, rec.Header().Get("Cache-Control"))
	}
}

func TestWithoutABuild(t *testing.T) {
	h, err := Handler(fstest.MapFS{})
	if err != nil {
		t.Fatal(err)
	}
	rec := get(t, h, "/", "")
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "make build") {
		t.Errorf("GET / = %d %q, want 503 that says what to run", rec.Code, rec.Body)
	}
}
