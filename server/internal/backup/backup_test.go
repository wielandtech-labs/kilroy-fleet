// SPDX-License-Identifier: AGPL-3.0-or-later

package backup

import (
	"bytes"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/photos/storage"
)

func TestToolAddress(t *testing.T) {
	for _, tt := range []struct{ address, database, password string }{
		{"postgres://kilroy:s%40crt@db:5432/kilroy?sslmode=disable", "postgres://kilroy@db:5432/kilroy?sslmode=disable", "s@crt"},
		{"postgresql://db/kilroy?password=secret&pool_max_conns=4", "postgresql://db/kilroy", "secret"},
		{"postgres://kilroy@db/kilroy?default_query_exec_mode=exec", "postgres://kilroy@db/kilroy", ""},
	} {
		database, password, err := toolAddress(tt.address)
		if err != nil || database != tt.database || password != tt.password {
			t.Errorf("toolAddress(%q) = %q, %q, %v", tt.address, database, password, err)
		}
	}
	if _, _, err := toolAddress("host=db password=secret"); err == nil || strings.Contains(err.Error(), "secret") {
		t.Errorf("another form: error = %v, want one without the password", err)
	}
}

func TestParsePhotoName(t *testing.T) {
	key := storage.Key{OrgID: uuid.New(), ObjectID: uuid.New()}
	if got, ok := parsePhotoName(photoName(key)); !ok || got != key {
		t.Errorf("parsePhotoName(%q) = %v, %v", photoName(key), got, ok)
	}
	org, object := key.OrgID.String(), key.ObjectID.String()
	for _, name := range []string{
		"", "photos/", "photos/../" + object + ".jpg", org + "/" + object + ".jpg", "photos/" + org + "/" + object,
		"photos/" + org + "/../" + object + ".jpg", "photos/" + strings.ToUpper(org+"/"+object) + ".jpg", "/photos/" + org + "/" + object + ".jpg",
	} {
		if _, ok := parsePhotoName(name); ok {
			t.Errorf("parsePhotoName(%q) accepts the name", name)
		}
	}
}

// Whatever changes or cuts off the file shows.
func TestDamagedFile(t *testing.T) {
	var file bytes.Buffer
	w := newWriter(&file, time.Unix(0, 0))
	if err := errors.Join(w.addJSON(headerName, header{Format: format}), w.addText(tagKeysName, "some content"), w.finish(footer{})); err != nil {
		t.Fatal(err)
	}
	check := func(content []byte) error {
		r := newReader(bytes.NewReader(content))
		for {
			if err := r.next(); err != nil {
				return err
			}
			if r.name == footerName {
				break
			}
			if err := r.copyTo(io.Discard); err != nil {
				return err
			}
		}
		sum := r.hash.Sum(nil)
		var last footer
		if err := r.json(&last); err != nil {
			return err
		}
		if last.SHA256 != hexOf(sum) {
			return ErrInvalid
		}
		return nil
	}
	if err := check(file.Bytes()); err != nil {
		t.Fatalf("the whole file: %v", err)
	}
	changed := bytes.Replace(file.Bytes(), []byte("some content"), []byte("same content"), 1)
	if err := check(changed); !errors.Is(err, ErrInvalid) {
		t.Errorf("a changed file: %v", err)
	}
	end := bytes.Index(file.Bytes(), []byte("sha256")) + len("sha256")
	for size := range slices.Values([]int{0, 100, 512, 1024, end / 2, end}) {
		if err := check(file.Bytes()[:size]); !errors.Is(err, ErrInvalid) {
			t.Errorf("the first %d bytes: %v", size, err)
		}
	}
}
