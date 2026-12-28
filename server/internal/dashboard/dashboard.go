// SPDX-License-Identifier: AGPL-3.0-or-later

// Package dashboard serves the web dashboard, whose built files are part of the binary.
package dashboard

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"fmt"
	"io/fs"
	"net/http"
	"path"
	"strings"
	"time"
)

//go:embed all:build
var embedded embed.FS

// Files returns the built dashboard. It has no files if the dashboard was not built before
// the binary.
func Files() fs.FS {
	files, err := fs.Sub(embedded, "build/dist")
	if err != nil {
		panic(err) // the path is a valid constant
	}
	return files
}

const (
	indexFile = "index.html"
	assetsDir = "assets/" // where Vite puts files that have a hash of their content in the name

	// The dashboard loads nothing from other servers, and no other site can show it in a
	// frame. Photos chosen in a form are blob: addresses.
	contentPolicy = "default-src 'self'; img-src 'self' blob: data:; object-src 'none'; " +
		"base-uri 'none'; form-action 'self'; frame-ancestors 'none'"
)

type file struct {
	content []byte
	etag    string
}

// Handler answers GET and HEAD requests with the dashboard's files. Every address that is
// not a file gets the page itself, which then shows the right screen or says that there is
// none, so that reloading a screen works.
func Handler(files fs.FS) (http.Handler, error) {
	loaded, err := load(files)
	if err != nil {
		return nil, fmt.Errorf("read the dashboard: %w", err)
	}
	if _, ok := loaded[indexFile]; !ok {
		return http.HandlerFunc(notBuilt), nil
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, "/")
		f, ok := loaded[name]
		if !ok && strings.HasPrefix(name, assetsDir) {
			w.Header().Set("Cache-Control", "no-store")
			http.Error(w, "Not found", http.StatusNotFound)
			return
		}
		if !ok {
			name, f = indexFile, loaded[indexFile]
		}
		h := w.Header()
		if strings.HasPrefix(name, assetsDir) {
			h.Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			h.Set("Cache-Control", "no-cache") // kept, but checked on each use
		}
		h.Set("ETag", f.etag)
		h.Set("Content-Security-Policy", contentPolicy)
		h.Set("X-Content-Type-Options", "nosniff")
		http.ServeContent(w, r, path.Base(name), time.Time{}, bytes.NewReader(f.content))
	}), nil
}

// load reads every file. A build without the dashboard has none.
func load(files fs.FS) (map[string]file, error) {
	loaded := map[string]file{}
	if _, err := fs.Stat(files, indexFile); err != nil {
		return loaded, nil //nolint:nilerr // nothing was built
	}
	err := fs.WalkDir(files, ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		content, err := fs.ReadFile(files, name)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(content)
		loaded[name] = file{content: content, etag: `"` + hex.EncodeToString(sum[:16]) + `"`}
		return nil
	})
	return loaded, err
}

func notBuilt(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	http.Error(w, "This build of the server has no dashboard. Build both with `make build`.", http.StatusServiceUnavailable)
}
