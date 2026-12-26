// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build integration

package audit_test

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/audit"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/db"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/testdb"
)

var now = time.Date(2026, 12, 26, 8, 0, 0, 0, time.UTC)

func newOrg(t *testing.T, pool *pgxpool.Pool) uuid.UUID {
	t.Helper()
	id := uuid.Must(uuid.NewV7())
	if err := db.New(pool).InsertOrg(t.Context(), db.InsertOrgParams{ID: id, Name: "Example Freight", CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	return id
}

func write(t *testing.T, pool *pgxpool.Pool, orgID uuid.UUID, then error) error {
	t.Helper()
	return pgx.BeginFunc(t.Context(), pool, func(tx pgx.Tx) error {
		err := audit.Write(t.Context(), tx, audit.Entry{
			OrgID: orgID, Actor: audit.CommandLine, Action: "org.created",
			Target: audit.Target{Kind: "org", ID: orgID}, At: now,
		})
		return errors.Join(err, then)
	})
}

func count(t *testing.T, pool *pgxpool.Pool) (n int) {
	t.Helper()
	if err := pool.QueryRow(t.Context(), "SELECT count(*) FROM audit_entries").Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestEntriesCannotBeChanged(t *testing.T) {
	t.Parallel()
	pool := testdb.New(t)
	if err := write(t, pool, newOrg(t, pool), nil); err != nil {
		t.Fatal(err)
	}
	for _, sql := range []string{
		"UPDATE audit_entries SET action = 'nothing'",
		"DELETE FROM audit_entries",
		"TRUNCATE audit_entries",
		"DROP TABLE audit_entries",
		"ALTER TABLE audit_entries DISABLE TRIGGER ALL",
	} {
		_, err := pool.Exec(t.Context(), sql)
		pgErr, ok := errors.AsType[*pgconn.PgError](err)
		if !ok || pgErr.Code != "42501" { // insufficient_privilege
			t.Errorf("%s: error = %v, want permission denied", sql, err)
		}
	}
	if n := count(t, pool); n != 1 {
		t.Errorf("%d entries, want 1", n)
	}
}

func TestEntryFollowsTheCallersTransaction(t *testing.T) {
	t.Parallel()
	pool := testdb.New(t)
	orgID, failure := newOrg(t, pool), errors.New("the change failed")
	if err := write(t, pool, orgID, failure); !errors.Is(err, failure) {
		t.Fatalf("error = %v, want %v", err, failure)
	}
	if n := count(t, pool); n != 0 {
		t.Errorf("%d entries after a rollback, want 0", n)
	}
}
