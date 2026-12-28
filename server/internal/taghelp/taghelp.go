// SPDX-License-Identifier: AGPL-3.0-or-later

// Package taghelp serves the page that people see when they open a tag's address in a
// browser instead of scanning it with the driver app.
package taghelp

import (
	"bytes"
	"crypto/sha256"
	_ "embed" // for the page and its text
	"encoding/base64"
	"encoding/json"
	"html/template"
	"net/http"
	"strings"
	"sync"
)

var (
	//go:embed page.html
	page string
	//go:embed style.css
	style string
	//go:embed en.json
	english []byte
)

var render = sync.OnceValue(func() []byte {
	var text map[string]string
	if err := json.Unmarshal(english, &text); err != nil {
		panic(err) // the file is part of the binary, and a test reads it
	}
	var out bytes.Buffer
	err := template.Must(template.New("page").Parse(page)).Execute(&out, struct {
		Style template.CSS
		Text  map[string]string
	}{template.CSS(style), text}) //nolint:gosec // our own file
	if err != nil {
		panic(err)
	}
	return out.Bytes()
})

// The page needs nothing but its own style.
var policy = sync.OnceValue(func() string {
	sum := sha256.Sum256([]byte(style))
	return "default-src 'none'; style-src 'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) +
		"'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'"
})

// ServeHTTP sends the same page for every address, whether or not it is that of a tag, so
// that it gives away nothing about a vehicle. It reads and records nothing.
func ServeHTTP(w http.ResponseWriter, _ *http.Request) {
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Content-Security-Policy", policy())
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Robots-Tag", "noindex")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cache-Control", "no-store") // the address can hold a one-time code
	_, _ = w.Write(render())
}

// LogPath hides which tag was opened.
func LogPath(path string) string {
	if strings.HasPrefix(path, "/t/") {
		return "/t/..."
	}
	return path
}
