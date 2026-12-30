// SPDX-License-Identifier: AGPL-3.0-or-later

// Package photos takes in the photos of inspections, defects and repairs, and removes those
// that no record needs.
package photos

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/access"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/clock"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/db"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/photos/storage"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/users"
)

// These errors and users.InvalidError are the caller's doing. Every other error is a fault.
var (
	ErrNotFound     = errors.New("no such photo in this organization, or it has not arrived yet")
	ErrHashMismatch = errors.New("the photo changed on the way; send it again")
	ErrNotPhoto     = errors.New("this is not a complete JPEG")
	ErrTooLarge     = errors.New("a photo can have at most 10 MiB, and 2048 pixels on its longer side")
	ErrDiffers      = errors.New("another photo has this ID")
)

// MaxBytes is the size of the largest upload.
const MaxBytes = 10 << 20

// keepUnused is how long a photo waits for the record that names it.
const keepUnused = 7 * 24 * time.Hour

// maxProblems is how many photos can fail to be deleted before a run gives up on an org.
const maxProblems = 20

var sha256Hex = regexp.MustCompile(`^[0-9a-f]{64}$`)

// Store reads and changes photos.
type Store struct {
	Pool    *pgxpool.Pool
	Clock   clock.Clock
	Storage storage.Storage
}

// Save stores a photo of the actor's org without its metadata. It is safe to call again with
// the same photo.
func (s Store) Save(ctx context.Context, actor access.Actor, id uuid.UUID, wantSHA256 string, body io.Reader) error {
	if id.Version() != 7 {
		return users.InvalidError("the ID of a photo must be a UUIDv7")
	}
	if !sha256Hex.MatchString(wantSHA256) {
		return users.InvalidError("sha256 must be 64 lower-case hex characters")
	}
	received, err := io.ReadAll(body)
	if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
		return ErrTooLarge
	} else if err != nil {
		return ErrHashMismatch // the connection broke
	}
	receivedHash := sha256.Sum256(received)
	if hex.EncodeToString(receivedHash[:]) != wantSHA256 {
		return ErrHashMismatch
	}
	content, err := clean(received)
	if err != nil {
		return err
	}
	storedHash := sha256.Sum256(content)

	// The row comes first, so that nothing is ever in the storage without one. RemoveUnused
	// then finds what a failed upload leaves behind.
	q, now := db.New(s.Pool), s.Clock.Now()
	claimed, err := q.ClaimPhoto(ctx, db.ClaimPhotoParams{
		ID: id, OrgID: actor.OrgID, ObjectID: uuid.New(), UploaderID: actor.UserID,
		ReceivedSha256: receivedHash[:], StoredSha256: storedHash[:], Now: now,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrDiffers
	} else if err != nil {
		return err
	}
	key := storage.Key{OrgID: actor.OrgID, ObjectID: claimed.ObjectID}
	if claimed.StoredAt != nil {
		// The device may delete its copy after this, so make sure that ours is still good.
		_, err := s.read(ctx, key, claimed.StoredSha256)
		if err == nil {
			return nil
		} else if !errors.Is(err, storage.ErrNotFound) && !errors.Is(err, errDamaged) {
			return fmt.Errorf("check photo %s: %w", id, err)
		}
	}
	if err := s.Storage.Put(ctx, key, content); err != nil {
		return fmt.Errorf("store photo %s: %w", id, err)
	}
	return q.FinishPhoto(ctx, db.FinishPhotoParams{StoredSha256: storedHash[:], Now: &now, OrgID: actor.OrgID, ID: id})
}

// Get returns the content of a photo.
func (s Store) Get(ctx context.Context, orgID, id uuid.UUID) ([]byte, error) {
	row, err := db.New(s.Pool).GetPhoto(ctx, db.GetPhotoParams{OrgID: orgID, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	} else if err != nil {
		return nil, err
	}
	content, err := s.read(ctx, storage.Key{OrgID: orgID, ObjectID: row.ObjectID}, row.StoredSha256)
	if err != nil {
		return nil, fmt.Errorf("read photo %s: %w", id, err)
	}
	return content, nil
}

// errDamaged is a fault, not something that a caller did.
var errDamaged = errors.New("the photo storage has other content than was saved")

func (s Store) read(ctx context.Context, key storage.Key, wantSHA256 []byte) ([]byte, error) {
	content, err := s.Storage.Get(ctx, key)
	if err != nil {
		return nil, err
	}
	if hash := sha256.Sum256(content); !bytes.Equal(hash[:], wantSHA256) {
		return nil, errDamaged
	}
	return content, nil
}

// RemoveUnused deletes the photos that no record names, once 7 days have passed since they were
// last sent. It returns how many there were. A problem in one org does not keep it from the
// others.
func (s Store) RemoveUnused(ctx context.Context) (int64, error) {
	orgIDs, err := db.New(s.Pool).ListOrgIDs(ctx)
	if err != nil {
		return 0, err
	}
	var total int64
	var problems []error
	for _, orgID := range orgIDs {
		count, err := s.removeUnused(ctx, orgID)
		total += count
		if err != nil {
			problems = append(problems, fmt.Errorf("org %s: %w", orgID, err))
		}
	}
	return total, errors.Join(problems...)
}

func (s Store) removeUnused(ctx context.Context, orgID uuid.UUID) (int64, error) {
	q := db.New(s.Pool)
	unused := db.ListUnusedPhotosParams{OrgID: orgID, Before: s.Clock.Now().Add(-keepUnused)}
	var err error
	if unused.Ids, err = q.ListUnusedPhotos(ctx, unused); err != nil {
		return 0, err
	}
	var count int64
	if len(unused.Ids) > 0 {
		err = pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
			q := db.New(tx)
			// Records are saved under this lock, so none can name a photo between the second
			// look and the end of the transaction.
			if err := q.LockOrg(ctx, orgID); err != nil {
				return err
			}
			count, err = s.Release(ctx, q, orgID, unused.Ids)
			return err
		})
		if err != nil {
			return 0, err
		}
	}

	// This also finds the content that an earlier run could not delete.
	return count, s.DeleteReleased(ctx, orgID)
}

// Release removes those of the photos that no record names and that were last sent more than 7
// days ago, and returns how many that were. The transaction of q must hold the org's lock. The
// content stays in the storage until DeleteReleased, which works even after a crash.
func (s Store) Release(ctx context.Context, q *db.Queries, orgID uuid.UUID, ids []uuid.UUID) (int64, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	now := s.Clock.Now()
	before := now.Add(-keepUnused)
	unused, err := q.ListUnusedPhotos(ctx, db.ListUnusedPhotosParams{OrgID: orgID, Before: before, Ids: ids})
	if err != nil {
		return 0, err
	}
	return q.RemovePhotos(ctx, db.RemovePhotosParams{OrgID: orgID, Ids: unused, Before: before, Now: now})
}

// DeleteReleased deletes the content of released photos from the storage.
func (s Store) DeleteReleased(ctx context.Context, orgID uuid.UUID) error {
	q := db.New(s.Pool)
	objects, err := q.ListRemovedPhotos(ctx, orgID)
	if err != nil {
		return err
	}
	var problems []error
	for _, id := range objects {
		err := s.Storage.Delete(ctx, storage.Key{OrgID: orgID, ObjectID: id})
		if err == nil {
			err = q.ForgetRemovedPhoto(ctx, db.ForgetRemovedPhotoParams{OrgID: orgID, ObjectID: id})
		}
		if err != nil {
			problems = append(problems, fmt.Errorf("delete %s from the photo storage: %w", id, err))
		}
		if len(problems) == maxProblems || ctx.Err() != nil {
			break // the storage is probably out of reach
		}
	}
	return errors.Join(problems...)
}

// Args starts the daily job that removes unused photos.
type Args struct{}

// Kind is the name of the job in the queue.
func (Args) Kind() string { return "remove_unused_photos" }

// Worker does the daily job.
type Worker struct {
	river.WorkerDefaults[Args]
	Store  Store
	Logger *slog.Logger
}

// Timeout allows for more than the usual minute, because the storage can be slow.
func (Worker) Timeout(*river.Job[Args]) time.Duration { return 10 * time.Minute }

// Work removes the unused photos of every org.
func (w Worker) Work(ctx context.Context, _ *river.Job[Args]) error {
	count, err := w.Store.RemoveUnused(ctx)
	if count > 0 {
		w.Logger.InfoContext(ctx, "removed photos that no record names", "count", count)
	}
	return err
}
