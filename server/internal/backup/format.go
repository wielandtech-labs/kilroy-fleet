// SPDX-License-Identifier: AGPL-3.0-or-later

package backup

import (
	"archive/tar"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/photos/storage"
)

// A backup is a tar file with these entries, in this order. The database comes after the
// photos, so that a restore changes the database only once it has checked the whole file.
const (
	headerName   = "kilroy-backup.json"
	photosFolder = "photos/"         // photos/ORG_ID/OBJECT_ID.jpg
	tagKeysName  = "tag-keys"        // only if asked for
	databaseName = "database.sql.gz" // from pg_dump
	footerName   = "complete.json"
)

// format goes up when older versions of kilroy can no longer read the file.
const format = 1

// maxEntry limits the entries that are read into memory. No photo is larger.
const maxEntry = 32 << 20 // bytes

var (
	// ErrInvalid means that a file is not a backup, or not a whole one.
	ErrInvalid = errors.New("this is not a complete backup")
	// ErrNewer means that a newer version of kilroy made the backup.
	ErrNewer = errors.New("a newer version of Kilroy made this backup")
)

type header struct {
	Format        int         `json:"format"`
	Version       string      `json:"kilroy_version"`
	SchemaVersion int64       `json:"schema_version"`
	CreatedAt     time.Time   `json:"created_at"`
	OrgIDs        []uuid.UUID `json:"org_ids"`
	TagKeys       bool        `json:"includes_tag_keys"`
}

type footer struct {
	Photos int `json:"photos"`
	// Lost are the photos that the database names but the storage does not have as they were saved.
	Lost   []string `json:"lost_photos"`
	SHA256 string   `json:"sha256"` // of the names, sizes and content of all entries before this one
}

type writer struct {
	tar  *tar.Writer
	hash hash.Hash
	at   time.Time
}

func newWriter(to io.Writer, at time.Time) *writer {
	return &writer{tar: tar.NewWriter(to), hash: sha256.New(), at: at}
}

func (w *writer) add(name string, size int64, content io.Reader) error {
	err := w.tar.WriteHeader(&tar.Header{Name: name, Size: size, Mode: 0o600, ModTime: w.at, Format: tar.FormatPAX})
	if err != nil {
		return err
	}
	describe(w.hash, name, size)
	if copied, err := io.Copy(io.MultiWriter(w.tar, w.hash), content); err != nil {
		return err
	} else if copied != size {
		return fmt.Errorf("%s has %d bytes instead of %d", name, copied, size)
	}
	return nil
}

func (w *writer) addText(name, content string) error {
	return w.add(name, int64(len(content)), strings.NewReader(content))
}

func (w *writer) addJSON(name string, value any) error {
	content, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	return w.addText(name, string(content)+"\n")
}

// finish writes the last entry.
func (w *writer) finish(f footer) error {
	f.SHA256 = hexOf(w.hash.Sum(nil))
	return errors.Join(w.addJSON(footerName, f), w.tar.Close())
}

func hexOf(sum []byte) string { return hex.EncodeToString(sum) }

type reader struct {
	tar  *tar.Reader
	hash hash.Hash
	name string
	size int64
}

func newReader(from io.Reader) *reader {
	return &reader{tar: tar.NewReader(from), hash: sha256.New()}
}

// next moves to the next entry. At the footer it does not add to the hash.
func (r *reader) next() error {
	h, err := r.tar.Next()
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, tar.ErrHeader) {
		return ErrInvalid
	} else if err != nil {
		return err
	}
	if h.Typeflag != tar.TypeReg {
		return ErrInvalid
	}
	r.name, r.size = h.Name, h.Size
	if r.name != footerName {
		describe(r.hash, r.name, r.size)
	}
	return nil
}

// copyTo writes the content of the current entry to w.
func (r *reader) copyTo(w io.Writer) error {
	_, err := io.Copy(io.MultiWriter(w, r.hash), r.tar)
	if errors.Is(err, io.ErrUnexpectedEOF) {
		return ErrInvalid
	}
	return err
}

func (r *reader) content() ([]byte, error) {
	if r.size > maxEntry {
		return nil, ErrInvalid
	}
	var content strings.Builder
	err := r.copyTo(&content)
	return []byte(content.String()), err
}

func (r *reader) json(value any) error {
	content, err := r.content()
	if err != nil {
		return err
	}
	if json.Unmarshal(content, value) != nil {
		return ErrInvalid
	}
	return nil
}

// describe makes the hash depend on where one entry ends and the next begins.
func describe(h hash.Hash, name string, size int64) {
	_, _ = fmt.Fprintf(h, "%q %d\n", name, size) // a hash never fails
}

func photoName(key storage.Key) string {
	return photosFolder + key.OrgID.String() + "/" + key.ObjectID.String() + ".jpg"
}

// parsePhotoName accepts only what photoName returns, so no name can lead out of the storage.
func parsePhotoName(name string) (key storage.Key, ok bool) {
	org, object, _ := strings.Cut(strings.TrimPrefix(name, photosFolder), "/")
	var orgErr, objectErr error
	key.OrgID, orgErr = uuid.Parse(org)
	key.ObjectID, objectErr = uuid.Parse(strings.TrimSuffix(object, ".jpg"))
	return key, orgErr == nil && objectErr == nil && photoName(key) == name
}
