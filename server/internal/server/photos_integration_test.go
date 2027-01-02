// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build integration

package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/access"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/photos"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/photos/storage"
)

// memory is a storage that can fail on purpose.
type memory struct {
	mu      sync.Mutex
	content map[storage.Key][]byte
	broken  error
}

func (m *memory) Put(_ context.Context, key storage.Key, content []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.broken == nil {
		m.content[key] = content
	}
	return m.broken
}

func (m *memory) Get(_ context.Context, key storage.Key) ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if content, ok := m.content[key]; ok {
		return content, m.broken
	}
	return nil, storage.ErrNotFound
}

func (m *memory) Delete(_ context.Context, key storage.Key) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.broken == nil {
		delete(m.content, key)
	}
	return m.broken
}

func (m *memory) Check(context.Context) error { return m.broken }

func newPhotoServer(t *testing.T) (*Server, *memory) {
	t.Helper()
	s, m := newUserServer(t), &memory{content: map[storage.Key][]byte{}}
	s.Photos = m
	return s, m
}

func photoPath(id uuid.UUID) string { return "/api/v1/photos/" + id.String() }

// upload sends a photo with the right hash.
func upload(t *testing.T, s *Server, actor access.Actor, id uuid.UUID, content []byte) *httptest.ResponseRecorder {
	t.Helper()
	hash := sha256.Sum256(content)
	return send(t, s, actor, http.MethodPut, photoPath(id)+"?sha256="+hex.EncodeToString(hash[:]), string(content))
}

func wantUploaded(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	if rec.Code != http.StatusNoContent || rec.Body.Len() > 0 {
		t.Fatalf("status = %d, want 204: %s", rec.Code, rec.Body)
	}
}

// picture returns a photo that differs for each shade.
func picture(t *testing.T, width int, shade byte) []byte {
	t.Helper()
	img := image.NewGray(image.Rect(0, 0, width, 8))
	for i := range img.Pix {
		img.Pix[i] = shade
	}
	var out bytes.Buffer
	if err := jpeg.Encode(&out, img, nil); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func TestUploadPhoto(t *testing.T) {
	t.Parallel()
	s, m := newPhotoServer(t)
	admin := newFleet(t, s)
	driver := access.Actor{OrgID: admin.OrgID, UserID: admin.UserID, Roles: []api.Role{api.RoleDriver}}
	sent, err := os.ReadFile("../photos/testdata/gps.jpg")
	if err != nil {
		t.Fatal(err)
	}
	id := newID()
	wantProblem(t, send(t, s, driver, http.MethodGet, photoPath(id), ""), http.StatusNotFound, "not_found")
	wantUploaded(t, upload(t, s, driver, id, sent))

	rec := send(t, s, admin, http.MethodGet, photoPath(id), "")
	got := rec.Body.Bytes()
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "image/jpeg" || rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("status %d, headers %v", rec.Code, rec.Header())
	}
	if _, err := jpeg.Decode(bytes.NewReader(got)); err != nil {
		t.Errorf("not a photo: %v", err)
	}
	for _, trace := range []string{"GPSLatitude", "41.8781", "\x88\x25"} {
		if !bytes.Contains(sent, []byte(trace)) || bytes.Contains(got, []byte(trace)) {
			t.Errorf("%q must be in the photo that was sent, and not in the one that was saved", trace)
		}
	}

	// Again, as when the first answer got lost.
	wantUploaded(t, upload(t, s, driver, id, sent))
	wantProblem(t, upload(t, s, driver, id, picture(t, 8, 1)), http.StatusConflict, "photo_differs")
	if len(m.content) != 1 {
		t.Errorf("%d photos in the storage, want 1", len(m.content))
	}

	// Another org neither sees the photo nor learns that its ID is taken.
	other := newOtherFleet(t, s)
	wantProblem(t, send(t, s, other, http.MethodGet, photoPath(id), ""), http.StatusNotFound, "not_found")
	theirs := picture(t, 8, 2)
	wantUploaded(t, upload(t, s, other, id, theirs))
	if rec := send(t, s, driver, http.MethodGet, photoPath(id), ""); !bytes.Equal(rec.Body.Bytes(), got) {
		t.Error("another org changed the photo")
	}

	// Someone who can change the storage cannot do so unseen.
	for key := range m.content {
		m.content[key] = theirs
	}
	wantProblem(t, send(t, s, driver, http.MethodGet, photoPath(id), ""), http.StatusInternalServerError, "internal")

	// A device that still has the photo repairs that, and also a loss.
	for range 2 {
		wantUploaded(t, upload(t, s, driver, id, sent))
		if rec := send(t, s, driver, http.MethodGet, photoPath(id), ""); !bytes.Equal(rec.Body.Bytes(), got) {
			t.Errorf("status %d after sending the photo again", rec.Code)
		}
		clear(m.content)
	}
}

func TestUploadRefusals(t *testing.T) {
	t.Parallel()
	s, m := newPhotoServer(t)
	admin, id, good := newFleet(t, s), newID(), picture(t, 8, 1)
	hash := sha256.Sum256(good)
	query := "?sha256=" + hex.EncodeToString(hash[:])

	cut := send(t, s, admin, http.MethodPut, photoPath(id)+query, string(good[:len(good)-5]))
	wantProblem(t, cut, http.StatusBadRequest, "hash_mismatch")
	for _, target := range []string{
		photoPath(id), photoPath(id) + "?sha256=" + strings.ToUpper(query[8:]), photoPath(id) + "?sha256=abc",
		photoPath(uuid.New()) + query, // not a UUIDv7
	} {
		wantProblem(t, send(t, s, admin, http.MethodPut, target, string(good)), http.StatusBadRequest, "bad_request")
	}
	for _, content := range []string{"", "text", "<html></html>", "\x89PNG\r\n\x1a\n", string(good[:len(good)-5])} {
		wantProblem(t, upload(t, s, admin, id, []byte(content)), http.StatusUnprocessableEntity, "not_a_photo")
	}
	wantProblem(t, upload(t, s, admin, id, picture(t, 2049, 1)), http.StatusRequestEntityTooLarge, "photo_too_large")
	wantProblem(t, upload(t, s, admin, id, make([]byte, photos.MaxBytes+1)), http.StatusRequestEntityTooLarge, "photo_too_large")
	if len(m.content) != 0 {
		t.Errorf("%d photos in the storage, want none", len(m.content))
	}

	// More than what other requests may send, and as much as is allowed. The end is cut off.
	wantUploaded(t, upload(t, s, admin, id, append(good, make([]byte, photos.MaxBytes-len(good))...)))
}

func TestUploadWhileTheStorageIsDown(t *testing.T) {
	t.Parallel()
	s, m := newPhotoServer(t)
	admin, id, photo := newFleet(t, s), newID(), picture(t, 8, 1)
	m.broken = errors.New("out of reach")
	wantProblem(t, upload(t, s, admin, id, photo), http.StatusInternalServerError, "internal")
	wantProblem(t, send(t, s, admin, http.MethodGet, photoPath(id), ""), http.StatusNotFound, "not_found")
	m.broken = nil
	wantUploaded(t, upload(t, s, admin, id, photo))
	if rec := send(t, s, admin, http.MethodGet, photoPath(id), ""); rec.Code != http.StatusOK {
		t.Errorf("status = %d, want 200", rec.Code)
	}
}

func TestUploadingTheSamePhotoAtOnce(t *testing.T) {
	t.Parallel()
	s, m := newPhotoServer(t)
	admin, id, photo := newFleet(t, s), newID(), picture(t, 8, 1)
	codes := make(chan int, 10)
	for range cap(codes) {
		go func() { codes <- upload(t, s, admin, id, photo).Code }()
	}
	for range cap(codes) {
		if code := <-codes; code != http.StatusNoContent {
			t.Errorf("status = %d, want 204", code)
		}
	}
	if len(m.content) != 1 {
		t.Errorf("%d photos in the storage, want 1", len(m.content))
	}
}

func TestRemoveUnusedPhotos(t *testing.T) {
	t.Parallel()
	s, m := newPhotoServer(t)
	g := newGarage(t, s, newFleet(t, s))
	other := newOtherFleet(t, s)
	shade := byte(0)
	add := func(actor access.Actor, id uuid.UUID) uuid.UUID {
		t.Helper()
		shade++
		wantUploaded(t, upload(t, s, actor, id, picture(t, 8, shade)))
		return id
	}
	remove := func(want int64) {
		t.Helper()
		if got, err := s.photos().RemoveUnused(t.Context()); err != nil || got != want {
			t.Errorf("removed %d, %v; want %d", got, err, want)
		}
	}
	has := func(actor access.Actor, id uuid.UUID) bool {
		return send(t, s, actor, http.MethodGet, photoPath(id), "").Code == http.StatusOK
	}

	sub, defect := g.broken("Cracked")
	sub.Record.Scans[0].PhotoIds = []uuid.UUID{newID(), newID()}
	repair := newID()
	used := []uuid.UUID{add(g.driver, sub.Record.Scans[0].PhotoIds[1]), add(g.driver, defect.PhotoIds[0]), add(g.mechanic, repair)}
	unused, theirs := add(g.driver, newID()), add(other, used[0]) // the same ID, but in an org without records
	again, last := newID(), picture(t, 8, 200)
	wantUploaded(t, upload(t, s, g.driver, again, last))
	m.broken = errors.New("out of reach")
	unfinished := newID()
	wantProblem(t, upload(t, s, g.driver, unfinished, picture(t, 8, 201)), http.StatusInternalServerError, "internal")
	m.broken = nil

	remove(0)
	g.submit(sub)
	g.apply(g.mechanic, defect.Id, "work", fmt.Sprintf(`,"description":"New one","photo_ids":[%q]`, repair))
	g.setClock(g.clock.Now().Add(7 * 24 * time.Hour))
	remove(0) // exactly 7 days
	wantUploaded(t, upload(t, s, g.driver, again, last))
	g.setClock(g.clock.Now().Add(time.Second))

	// What the storage cannot delete now goes later.
	m.broken = errors.New("out of reach")
	if count, err := s.photos().RemoveUnused(t.Context()); err == nil || count != 3 {
		t.Errorf("removed %d, %v; want 3 and an error", count, err)
	}
	m.broken = nil
	if len(m.content) != 6 {
		t.Errorf("%d photos in the storage, want still all 6", len(m.content))
	}
	remove(0)
	if len(m.content) != 4 {
		t.Errorf("%d photos in the storage, want the 3 in use and the one that was sent again", len(m.content))
	}
	for _, id := range append(used, again) {
		if !has(g.admin, id) {
			t.Errorf("photo %s is gone", id)
		}
	}
	if has(g.admin, unused) || has(other, theirs) {
		t.Error("an unused photo is still there")
	}
	var left int
	if err := s.Pool.QueryRow(t.Context(), "SELECT count(*) FROM removed_photos").Scan(&left); err != nil || left != 0 {
		t.Errorf("%d photos still to delete, %v", left, err)
	}

	// Its record can still arrive. The phone then sends the photo again.
	add(g.driver, unused)
	g.setClock(g.clock.Now().Add(365 * 24 * time.Hour))
	remove(2)
	for _, id := range used {
		if !has(g.admin, id) {
			t.Errorf("photo %s is gone after a year", id)
		}
	}
}

// A record that is being saved while photos are removed must keep its photo.
func TestRemovingWaitsForRecords(t *testing.T) {
	t.Parallel()
	s, _ := newPhotoServer(t)
	g := newGarage(t, s, newFleet(t, s))
	d := g.report(g.truck, "minor")
	photo := newID()
	wantUploaded(t, upload(t, s, g.driver, photo, picture(t, 8, 1)))
	g.setClock(g.clock.Now().Add(8 * 24 * time.Hour))

	tx, err := s.Pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(context.WithoutCancel(t.Context())) //nolint:errcheck // fails after the commit
	if _, err := tx.Exec(t.Context(), "SELECT id FROM orgs WHERE id = $1 FOR NO KEY UPDATE", g.admin.OrgID); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	var count int64
	go func() {
		var err error
		count, err = s.photos().RemoveUnused(t.Context())
		done <- err
	}()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	for waiting := false; !waiting; {
		err := s.Pool.QueryRow(ctx, `SELECT EXISTS (
			SELECT FROM pg_locks l JOIN pg_stat_activity a ON a.pid = l.pid WHERE NOT l.granted AND a.datname = current_database())`).Scan(&waiting)
		if err != nil {
			t.Fatal(err)
		}
	}
	_, err = tx.Exec(t.Context(), `INSERT INTO defect_events (org_id, defect_id, number, kind, actor_id, at, text, photo_ids)
		VALUES ($1, $2, 2, 'commented', $3, now(), 'x', ARRAY[$4::uuid])`, g.admin.OrgID, d.Id, g.admin.UserID, photo)
	if err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil || count != 0 {
		t.Errorf("removed %d, %v; want none", count, err)
	}
	if rec := send(t, s, g.admin, http.MethodGet, photoPath(photo), ""); rec.Code != http.StatusOK {
		t.Errorf("status = %d, want 200", rec.Code)
	}
}

// ListUnusedPhotos must know every column that names photos, or it deletes some in use.
func TestEveryPhotoColumnIsChecked(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	rows, _ := s.Pool.Query(t.Context(), `SELECT table_name || '.' || column_name FROM information_schema.columns
		WHERE table_schema = 'public' AND column_name ~ 'photo' AND table_name !~ 'photo'
			AND column_name <> 'no_photo_reason' -- says why there is none
			AND table_name NOT IN ('phone_unsent', 'held_reports') -- photos that a phone could not send, which is no reason to keep one
		ORDER BY 1`)
	got, err := pgx.CollectRows(rows, pgx.RowTo[string])
	want := []string{"answers.defect_photo_ids", "defect_events.photo_ids", "zone_scans.photo_ids"}
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("columns = %q, %v; want %q. Add a new one to ListUnusedPhotos in queries/photos.sql, with an index, and then here", got, err, want)
	}
}
