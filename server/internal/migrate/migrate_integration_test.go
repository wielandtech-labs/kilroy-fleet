// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build integration

package migrate_test

import (
	"log/slog"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivermigrate"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/postgres"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/migrate"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/testdb"
)

func TestUp(t *testing.T) {
	t.Parallel()
	pool := testdb.NewEmpty(t)
	wantPending(t, pool, true)

	// Two at once, as when two servers start together.
	errs := make(chan error, 2)
	for range 2 {
		go func() { errs <- migrate.Up(t.Context(), pool, slog.New(slog.DiscardHandler)) }()
	}
	for range 2 {
		if err := <-errs; err != nil {
			t.Error(err)
		}
	}
	wantPending(t, pool, false)
}

// Hosted Postgres services give their customers a user that can create roles but is not a
// superuser.
func TestUpWithoutSuperuser(t *testing.T) {
	t.Parallel()
	// Its own container, because roles are shared by every database in one.
	container, err := postgres.Run(t.Context(), testdb.Image, postgres.BasicWaitStrategies())
	testcontainers.CleanupContainer(t, container)
	if err != nil {
		t.Fatalf("start Postgres: %v", err)
	}
	url, err := container.ConnectionString(t.Context(), "sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	super, err := pgxpool.New(t.Context(), url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(super.Close)
	for _, sql := range []string{"CREATE ROLE owner LOGIN CREATEROLE PASSWORD 'owner'", "CREATE DATABASE owned OWNER owner"} {
		if _, err := super.Exec(t.Context(), sql); err != nil {
			t.Fatal(err)
		}
	}
	cfg := super.Config()
	cfg.ConnConfig.User, cfg.ConnConfig.Password, cfg.ConnConfig.Database = "owner", "owner", "owned"
	owner, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(owner.Close)

	if err := migrate.Up(t.Context(), owner, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatal(err)
	}
	wantPending(t, testdb.AsApp(t, owner), false)
}

func wantPending(t *testing.T, pool *pgxpool.Pool, want bool) {
	t.Helper()
	got, err := migrate.Pending(t.Context(), pool)
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Errorf("Pending() = %v, want %v", got, want)
	}
}

func TestDatabasesAreIsolated(t *testing.T) {
	t.Parallel()
	one, two := testdb.New(t), testdb.New(t)
	if _, err := one.Exec(t.Context(), "INSERT INTO river_queue (name) VALUES ('only here')"); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := two.QueryRow(t.Context(), "SELECT count(*) FROM river_queue").Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Errorf("the second database has %d rows from the first", count)
	}
}

// Fails when a River upgrade brings schema changes that our migrations lack.
func TestRiverSchemaMatches(t *testing.T) {
	t.Parallel()
	theirs := testdb.NewEmpty(t)
	migrator, err := rivermigrate.New(riverpgxv5.New(theirs), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := migrator.Migrate(t.Context(), rivermigrate.DirectionUp, nil); err != nil {
		t.Fatal(err)
	}

	got, want := riverSchema(t, testdb.New(t)), riverSchema(t, theirs)
	if len(want) < 40 {
		t.Fatalf("found only %d parts of River's schema", len(want))
	}
	for _, line := range want {
		if !slices.Contains(got, line) {
			t.Errorf("missing: %s", line)
		}
	}
	for _, line := range got {
		if !slices.Contains(want, line) {
			t.Errorf("not in River: %s", line)
		}
	}
}

// riverSchema describes everything named river_*, one line each. River's own record of
// migrations is left out, because goose keeps ours.
func riverSchema(t *testing.T, pool *pgxpool.Pool) []string {
	t.Helper()
	rows, _ := pool.Query(t.Context(), `
		SELECT format('column %s.%s %s not null %s default %s unlogged %s', c.relname, a.attname,
		         format_type(a.atttypid, a.atttypmod), a.attnotnull, pg_get_expr(d.adbin, d.adrelid), c.relpersistence = 'u')
		  FROM pg_attribute a
		  JOIN pg_class c ON c.oid = a.attrelid AND c.relkind = 'r'
		  LEFT JOIN pg_attrdef d ON d.adrelid = a.attrelid AND d.adnum = a.attnum
		  WHERE a.attnum > 0 AND NOT a.attisdropped AND c.relname LIKE 'river\_%' AND c.relname <> 'river_migration'
		UNION ALL
		SELECT format('constraint %s.%s %s', c.relname, n.conname, pg_get_constraintdef(n.oid))
		  FROM pg_constraint n JOIN pg_class c ON c.oid = n.conrelid
		  WHERE c.relname LIKE 'river\_%' AND c.relname <> 'river_migration'
		UNION ALL
		SELECT 'index ' || indexdef FROM pg_indexes
		  WHERE tablename LIKE 'river\_%' AND tablename <> 'river_migration'
		UNION ALL
		SELECT format('trigger %s.%s', c.relname, g.tgname)
		  FROM pg_trigger g JOIN pg_class c ON c.oid = g.tgrelid
		  WHERE c.relname LIKE 'river\_%' AND NOT g.tgisinternal
		UNION ALL
		SELECT 'function ' || regexp_replace(pg_get_functiondef(oid), '\s+', ' ', 'g')
		  FROM pg_proc WHERE proname LIKE 'river\_%'
		UNION ALL
		SELECT format('enum %s %s', y.typname, string_agg(e.enumlabel, ',' ORDER BY e.enumsortorder))
		  FROM pg_enum e JOIN pg_type y ON y.oid = e.enumtypid GROUP BY y.typname`)
	lines, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	return lines
}
