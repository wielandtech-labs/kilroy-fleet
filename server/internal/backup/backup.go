// SPDX-License-Identifier: AGPL-3.0-or-later

// Package backup copies the database and the photos to one file, and back.
package backup

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/audit"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/clock"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/db"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/migrate"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/photos/storage"
)

// Store holds what a backup covers. Pool connects as the owner of the database, because the
// server's own role may not read everything.
type Store struct {
	Pool    *pgxpool.Pool
	Photos  storage.Storage
	Clock   clock.Clock
	Logger  *slog.Logger
	Version string // of this program
}

// ErrPhotosLost means that a backup is finished, but some photos were already lost before it.
var ErrPhotosLost = errors.New("photos are missing or damaged in the photo storage")

// Write writes a backup to w while the server keeps running. The database is copied as it was
// at one moment, with the photos that it had then. tagKeys is left out if it is empty.
//
// Photos that the storage has lost do not stop it: the error is then ErrPhotosLost, and the
// backup has everything else.
func (s Store) Write(ctx context.Context, w io.Writer, tagKeys string) error {
	database, err := os.CreateTemp("", "kilroy-database-*")
	if err != nil {
		return err
	}
	defer func() { _ = database.Close(); _ = os.Remove(database.Name()) }()
	head, photos, err := s.dump(ctx, database)
	if err != nil {
		return err
	}
	head.TagKeys = tagKeys != ""

	file := newWriter(w, head.CreatedAt)
	if err := file.addJSON(headerName, head); err != nil {
		return err
	}
	last := footer{Lost: []string{}}
	for _, photo := range photos {
		key := storage.Key{OrgID: photo.OrgID, ObjectID: photo.ObjectID}
		content, err := s.Photos.Get(ctx, key)
		if err != nil && !errors.Is(err, storage.ErrNotFound) {
			return fmt.Errorf("read %s from the photo storage: %w", photoName(key), err)
		}
		if err != nil {
			// The server may have deleted it in the meantime, because no record names it.
			if stored, err := db.New(s.Pool).IsPhotoStored(ctx, db.IsPhotoStoredParams(photoID(key))); err != nil {
				return err
			} else if !stored {
				continue
			}
		}
		if hash := sha256.Sum256(content); err != nil || !bytes.Equal(hash[:], photo.StoredSha256) {
			s.Logger.ErrorContext(ctx, "a photo is lost", "photo", photoName(key), "damaged", err == nil)
			last.Lost = append(last.Lost, photoName(key))
			continue
		}
		if err := file.add(photoName(key), int64(len(content)), bytes.NewReader(content)); err != nil {
			return err
		}
		last.Photos++
	}
	if tagKeys != "" {
		if err := file.addText(tagKeysName, tagKeys); err != nil {
			return err
		}
	}
	size, err := database.Seek(0, io.SeekEnd)
	if err == nil {
		_, err = database.Seek(0, io.SeekStart)
	}
	if err == nil {
		err = file.add(databaseName, size, database)
	}
	if err == nil {
		err = file.finish(last)
	}
	if err != nil {
		return err
	}
	s.Logger.InfoContext(ctx, "the backup is complete", "photos", last.Photos, "lost_photos", len(last.Lost), "includes_tag_keys", head.TagKeys)
	if len(last.Lost) > 0 {
		return fmt.Errorf("%w: %d. The backup has everything else", ErrPhotosLost, len(last.Lost))
	}
	return nil
}

type photoID struct{ OrgID, ObjectID uuid.UUID }

// Audit notes in the log of each org that a backup was made. Whoever gets it from standard output
// can still fail to save it, which Confirm is for.
func (s Store) Audit(ctx context.Context, withTagKeys bool) error {
	return s.note(ctx, "backup.created", struct {
		TagKeys bool `json:"includes_tag_keys"`
	}{withTagKeys})
}

// Confirm notes in the log of each org that the file of a backup is complete and in its place.
// The metrics take the time of the last backup from this entry.
func (s Store) Confirm(ctx context.Context) error {
	return s.note(ctx, "backup.saved", nil)
}

func (s Store) note(ctx context.Context, action string, after any) error {
	return pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		orgIDs, err := db.New(tx).ListOrgIDs(ctx)
		if err != nil {
			return err
		}
		for _, id := range orgIDs {
			err := audit.Write(ctx, tx, audit.Entry{
				OrgID: id, Actor: audit.CommandLine, Action: action, Target: audit.Target{Kind: "org", ID: id}, At: s.Clock.Now(),
				After: after,
			})
			if err != nil {
				return err
			}
		}
		return nil
	})
}

// dump writes the database to a file, and lists the photos that it has at the same moment.
func (s Store) dump(ctx context.Context, to io.Writer) (header, []db.ListStoredPhotosRow, error) {
	head := header{Format: format, Version: s.Version, CreatedAt: s.Clock.Now().Truncate(time.Second)}
	var photos []db.ListStoredPhotosRow
	err := pgx.BeginTxFunc(ctx, s.Pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		var snapshot string
		err := tx.QueryRow(ctx, "SELECT pg_export_snapshot()").Scan(&snapshot)
		if err != nil {
			return err
		}
		if head.SchemaVersion, err = migrate.Version(ctx, tx); err != nil {
			return err
		}
		q := db.New(tx)
		if head.OrgIDs, err = q.ListOrgIDs(ctx); err != nil {
			return err
		}
		if photos, err = q.ListStoredPhotos(ctx); err != nil {
			return err
		}
		cmd, err := postgresTool(ctx, s.Pool.Config().ConnString(), "pg_dump", "--snapshot="+snapshot, "--format=plain", "--encoding=UTF8",
			// The new server can have another owner, and what is in unlogged tables does not outlive a crash either.
			"--no-owner", "--no-tablespaces", "--no-publications", "--no-subscriptions", "--no-unlogged-table-data")
		if err != nil {
			return err
		}
		compressed := gzip.NewWriter(to)
		if err := runTool(cmd, nil, compressed); err != nil {
			return err
		}
		return compressed.Close()
	})
	if err != nil {
		return header{}, nil, fmt.Errorf("copy the database: %w", err)
	}
	return head, photos, nil
}
