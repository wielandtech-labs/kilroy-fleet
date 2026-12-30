// SPDX-License-Identifier: AGPL-3.0-or-later

// Package migrate brings the database up to the version this server needs.
package migrate

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"slices"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/lock"

	"github.com/wielandtech-labs/kilroy-fleet/server/migrations"
)

// undefinedTable is the Postgres error code for a table that does not exist.
const undefinedTable = "42P01"

// Up applies every pending migration. Two servers can call it at once: a lock makes
// the second wait for the first.
func Up(ctx context.Context, pool *pgxpool.Pool, logger *slog.Logger) error {
	db := stdlib.OpenDBFromPool(pool)
	defer func() { _ = db.Close() }()

	locker, err := lock.NewPostgresSessionLocker(lock.WithLockTimeout(1, 300))
	if err != nil {
		return err
	}
	provider, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS, goose.WithSessionLocker(locker))
	if err != nil {
		return err
	}
	results, err := provider.Up(ctx)
	for _, r := range results {
		logger.InfoContext(ctx, "applied migration", "file", r.Source.Path, "duration_ms", r.Duration.Milliseconds())
	}
	if err != nil {
		return fmt.Errorf("apply migrations: %w", err)
	}
	return nil
}

// Pending reports whether the database lacks a migration this server needs. It only
// reads. Migrations from a newer server do not count, so that an upgrade can run
// them while this server still handles requests.
func Pending(ctx context.Context, pool *pgxpool.Pool) (bool, error) {
	needed, err := versions()
	if err != nil {
		return false, err
	}
	rows, _ := pool.Query(ctx, "SELECT DISTINCT version_id FROM goose_db_version WHERE is_applied")
	applied, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok && pgErr.Code == undefinedTable {
		return true, nil // nothing has been migrated yet
	}
	if err != nil {
		return false, fmt.Errorf("read applied migrations: %w", err)
	}
	for _, v := range applied {
		delete(needed, v)
	}
	return len(needed) > 0, nil
}

// Version returns the latest migration that a database has.
func Version(ctx context.Context, tx pgx.Tx) (version int64, err error) {
	err = tx.QueryRow(ctx, "SELECT max(version_id) FROM goose_db_version WHERE is_applied").Scan(&version)
	return version, err
}

// Newest returns the latest migration that this server knows.
func Newest() (int64, error) {
	known, err := versions()
	if err != nil {
		return 0, err
	}
	return slices.Max(slices.Collect(maps.Keys(known))), nil
}

func versions() (map[int64]bool, error) {
	files, err := fs.Glob(migrations.FS, "*.sql")
	if err != nil {
		return nil, err
	}
	found := make(map[int64]bool, len(files))
	for _, file := range files {
		v, err := goose.NumericComponent(file)
		if err != nil {
			return nil, fmt.Errorf("migration %s: %w", file, err)
		}
		found[v] = true
	}
	return found, nil
}
