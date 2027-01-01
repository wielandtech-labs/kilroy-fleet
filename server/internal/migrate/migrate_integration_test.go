// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build integration

package migrate_test

import (
	"errors"
	"log/slog"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivermigrate"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/postgres"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/migrate"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/testdb"
	"github.com/wielandtech-labs/kilroy-fleet/server/migrations"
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

// Defects in inspections from before version 8 must not get lost.
func TestDefectsOfOlderInspections(t *testing.T) {
	t.Parallel()
	pool := testdb.NewEmpty(t)
	conn := stdlib.OpenDBFromPool(pool)
	defer conn.Close() //nolint:errcheck // the database is dropped anyway
	provider, err := goose.NewProvider(goose.DialectPostgres, conn, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := provider.UpTo(t.Context(), 7); err != nil {
		t.Fatal(err)
	}
	// IDs end in: 1 org, 2 driver, 3 site, 4 type, 5 vehicle, 6 zone, 7 and 8 components,
	// 9 version, a walkaround, b inspection, c and d answers, e defect, f signature.
	_, err = pool.Exec(t.Context(), strings.ReplaceAll(`
		INSERT INTO orgs (id, name, created_at) VALUES ('#1', 'Example Freight', '2026-12-01Z');
		INSERT INTO users (id, org_id, name, email, created_at) VALUES ('#2', '#1', 'Sam', 'sam@example.com', '2026-12-01Z');
		INSERT INTO sites (id, org_id, name, time_zone, created_at) VALUES ('#3', '#1', 'North', 'UTC', '2026-12-01Z');
		INSERT INTO vehicle_types (id, org_id, name, inspection_types, rule_set, created_at) VALUES ('#4', '#1', 'Tractor', '{pre_trip}', 'none', '2026-12-01Z');
		INSERT INTO vehicles (id, org_id, unit_number, type_id, site_id, meter_unit, status, serial_number, created_at)
			VALUES ('#5', '#1', 'T-1', '#4', '#3', 'mi', 'active', '1', '2026-12-01Z');
		INSERT INTO zones (id, org_id, type_id) VALUES ('#6', '#1', '#4');
		INSERT INTO components (id, org_id, type_id) VALUES ('#7', '#1', '#4'), ('#8', '#1', '#4');
		INSERT INTO template_versions (id, org_id, type_id, inspection_type, number, rule_set, published_at, content) VALUES ('#9', '#1', '#4', 'pre_trip', 1, 'none', '2026-12-01Z',
			'{"zones":[{"id":"#6","name":"Front","components":[{"id":"#7","name":"Horn","default_severity":"minor"},{"id":"#8","name":"Lights","default_severity":"safety"}]}]}');
		INSERT INTO walkarounds (id, org_id, driver_id, created_at) VALUES ('#a', '#1', '#2', '2026-12-02Z');
		INSERT INTO inspections (id, org_id, walkaround_id, vehicle_id, template_version_id, phone_time_at_sync, received_at, completed_at)
			VALUES ('#b', '#1', '#a', '#5', '#9', '2026-12-02 09:00Z', '2026-12-02 09:00Z', '2026-12-02 08:00Z');
		INSERT INTO answers (id, org_id, inspection_id, component_id, result, defect_id, defect_note, defect_photo_ids)
			VALUES ('#c', '#1', '#b', '#7', 'ok', NULL, NULL, NULL), ('#d', '#1', '#b', '#8', 'defect', '#e', 'Out', '{#6}');
		INSERT INTO signatures (id, org_id, inspection_id, signer_id, signed_at, statement, record_sha256)
			VALUES ('#f', '#1', '#b', '#2', '2026-12-02 08:00Z', 'I inspected it.', sha256('x'));
	`, "#", "01932c07-9a3e-7b52-8f4d-2c6e1a90b70"))
	if err != nil {
		t.Fatal(err)
	}
	// An owner's default privileges must not open the history.
	if _, err := pool.Exec(t.Context(), "ALTER DEFAULT PRIVILEGES GRANT ALL ON TABLES TO kilroy_app"); err != nil {
		t.Fatal(err)
	}
	if err := migrate.Up(t.Context(), pool, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatal(err)
	}
	var open, locked bool
	err = pool.QueryRow(t.Context(), `SELECT has_column_privilege('kilroy_app', 'defects', 'status', 'UPDATE'),
		NOT has_column_privilege('kilroy_app', 'defects', 'reported_at', 'UPDATE') AND NOT has_table_privilege('kilroy_app', 'defects', 'DELETE, TRUNCATE')
		AND NOT has_any_column_privilege('kilroy_app', 'defect_events', 'UPDATE') AND NOT has_table_privilege('kilroy_app', 'defect_events', 'DELETE, TRUNCATE')`).Scan(&open, &locked)
	if err != nil || !open || !locked {
		t.Errorf("the status can be updated: %v; everything else is locked: %v; %v", open, locked, err)
	}
	rows, _ := pool.Query(t.Context(), `SELECT concat_ws(' ', right(d.id::text, 1), right(vehicle_id::text, 1), right(component_id::text, 1), zone_name, component_name,
		reported_at = '2026-12-02 08:00Z', d.status, d.severity, revision, number, kind, right(actor_id::text, 1), at = '2026-12-02 09:00Z',
		e.status, e.severity, text, right(inspection_id::text, 1), cardinality(photo_ids))
		FROM defects d JOIN defect_events e ON e.org_id = d.org_id AND e.defect_id = d.id`)
	got, err := pgx.CollectRows(rows, pgx.RowTo[string])
	want := []string{"e 5 8 Front Lights t open safety 1 1 reported 2 t open safety Out b 1"}
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("defects = %q, %v, want %q", got, err, want)
	}

	// An older server that is still running cannot save a defect that nothing tracks.
	_, err = pool.Exec(t.Context(), `INSERT INTO answers (id, org_id, inspection_id, component_id, result, defect_id, defect_note, defect_photo_ids)
		SELECT gen_random_uuid(), org_id, inspection_id, component_id, result, gen_random_uuid(), defect_note, defect_photo_ids FROM answers WHERE result = 'defect'`)
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); !ok || pgErr.ConstraintName != "answers_defect_is_tracked" {
		t.Errorf("saving a report that nothing tracks: %v", err)
	}
}

// Inspections that arrived before the server matched them must not leave their rows to be missed.
func TestExpectedRowsOfOlderInspections(t *testing.T) {
	t.Parallel()
	pool := testdb.NewEmpty(t)
	conn := stdlib.OpenDBFromPool(pool)
	defer conn.Close() //nolint:errcheck // the database is dropped anyway
	provider, err := goose.NewProvider(goose.DialectPostgres, conn, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := provider.UpTo(t.Context(), 11); err != nil {
		t.Fatal(err)
	}
	// IDs end in: 1 org, 2 driver, 3 site, 4 type, 5 vehicle, 9 version, a walkarounds, b
	// inspections, e expected inspections. The day begins at 06:00 UTC.
	_, err = pool.Exec(t.Context(), strings.ReplaceAll(`
		INSERT INTO orgs (id, name, created_at) VALUES ('#01', 'Example Freight', '2026-12-01Z');
		INSERT INTO users (id, org_id, name, email, created_at) VALUES ('#02', '#01', 'Sam', 'sam@example.com', '2026-12-01Z');
		INSERT INTO sites (id, org_id, name, time_zone, created_at) VALUES ('#03', '#01', 'North', 'America/Chicago', '2026-12-01Z');
		INSERT INTO vehicle_types (id, org_id, name, inspection_types, rule_set, created_at) VALUES ('#04', '#01', 'Tractor', '{pre_trip,post_trip}', 'none', '2026-12-01Z');
		INSERT INTO vehicles (id, org_id, unit_number, type_id, site_id, meter_unit, status, serial_number, created_at)
			VALUES ('#05', '#01', 'T-1', '#04', '#03', 'mi', 'active', '1', '2026-12-01Z');
		INSERT INTO template_versions (id, org_id, type_id, inspection_type, number, rule_set, published_at, content)
			VALUES ('#09', '#01', '#04', 'pre_trip', 1, 'none', '2026-12-01Z', '{"zones":[]}');
		INSERT INTO walkarounds (id, org_id, driver_id, created_at)
			SELECT ('#a' || n)::uuid, '#01', '#02', '2026-12-02Z' FROM generate_series(1, 4) n;
		INSERT INTO inspections (id, org_id, walkaround_id, vehicle_id, template_version_id, phone_time_at_sync, received_at, completed_at)
			SELECT ('#b' || n)::uuid, '#01', ('#a' || n)::uuid, '#05', '#09', '2026-12-09Z', '2026-12-09Z', at::timestamptz
			FROM (VALUES (1, '2026-12-02 15:00Z'), (2, '2026-12-02 13:00Z'), (3, '2026-12-04 05:30Z'), (4, '2026-12-05 05:59Z')) v (n, at);
		INSERT INTO expected_inspections (id, org_id, vehicle_id, inspection_type, day, site_id, time_zone, deadline_at, grace_ends_at)
			SELECT ('#e' || n)::uuid, '#01', '#05', kind, day::date, '#03', 'America/Chicago', day::timestamp AT TIME ZONE 'UTC' + '14h', day::timestamp AT TIME ZONE 'UTC' + '15h'
			FROM (VALUES (1, 'pre_trip', '2026-12-02'), (2, 'post_trip', '2026-12-02'), (3, 'pre_trip', '2026-12-03'), (5, 'pre_trip', '2026-12-05')) v (n, kind, day);
	`, "#", "01932c07-9a3e-7b52-8f4d-2c6e1a90b7"))
	if err != nil {
		t.Fatal(err)
	}
	if err := migrate.Up(t.Context(), pool, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatal(err)
	}
	rows, _ := pool.Query(t.Context(), `SELECT concat_ws(' ', right(e.id::text, 2), e.status, right(e.inspection_id::text, 2),
			c.number, c.from_status, c.to_status, c.cause, right(c.inspection_id::text, 2))
		FROM expected_inspections e LEFT JOIN expected_inspection_changes c ON c.expected_inspection_id = e.id ORDER BY e.id`)
	got, err := pgx.CollectRows(rows, pgx.RowTo[string])
	want := []string{"e1 done b2 1 due done inspection b2", "e2 due", "e3 late b3 1 due late inspection b3", "e5 due"}
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("rows = %q, %v, want %q", got, err, want)
	}
}

// Phones must also get the records from before the server kept track of changes.
func TestSyncOfOlderRecords(t *testing.T) {
	t.Parallel()
	pool := testdb.NewEmpty(t)
	conn := stdlib.OpenDBFromPool(pool)
	defer conn.Close() //nolint:errcheck // the database is dropped anyway
	provider, err := goose.NewProvider(goose.DialectPostgres, conn, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := provider.UpTo(t.Context(), 13); err != nil {
		t.Fatal(err)
	}
	// IDs end in: 1 org, 3 site, 4 type, 5 vehicle, 6 retired vehicle, 7 zone, 8 and 9
	// versions, a tag, b tag that was taken off.
	_, err = pool.Exec(t.Context(), strings.ReplaceAll(`
		INSERT INTO orgs (id, name, created_at) VALUES ('#1', 'Example Freight', '2026-12-01Z');
		INSERT INTO sites (id, org_id, name, time_zone, created_at) VALUES ('#3', '#1', 'North', 'UTC', '2026-12-01Z');
		INSERT INTO vehicle_types (id, org_id, name, inspection_types, rule_set, created_at) VALUES ('#4', '#1', 'Tractor', '{pre_trip}', 'none', '2026-12-01Z');
		INSERT INTO vehicles (id, org_id, unit_number, type_id, site_id, meter_unit, status, serial_number, created_at)
			VALUES ('#5', '#1', 'T-1', '#4', '#3', 'mi', 'active', '1', '2026-12-01Z'), ('#6', '#1', 'T-2', '#4', '#3', 'mi', 'retired', '2', '2026-12-01Z');
		INSERT INTO zones (id, org_id, type_id) VALUES ('#7', '#1', '#4');
		INSERT INTO template_versions (id, org_id, type_id, inspection_type, number, rule_set, published_at, content)
			VALUES ('#8', '#1', '#4', 'pre_trip', 1, 'none', '2026-12-01Z', '{"zones":[]}'), ('#9', '#1', '#4', 'pre_trip', 2, 'none', '2026-12-01Z', '{"zones":[]}');
		INSERT INTO tags (id, org_id, public_id, status, created_at)
			VALUES ('#a', '#1', 'aaaaaaaaaaaaaaaaaaaaaaaaaa', 'active', '2026-12-01Z'), ('#b', '#1', 'bbbbbbbbbbbbbbbbbbbbbbbbbb', 'unassigned', '2026-12-01Z');
		INSERT INTO tag_assignments (id, org_id, tag_id, vehicle_id, zone_id, started_at, ended_at)
			VALUES ('#c', '#1', '#b', '#5', '#7', '2026-12-01Z', '2026-12-02Z'), ('#d', '#1', '#a', '#5', '#7', '2026-12-02Z', NULL);
	`, "#", "01932c07-9a3e-7b52-8f4d-2c6e1a90b70"))
	if err != nil {
		t.Fatal(err)
	}
	if err := migrate.Up(t.Context(), pool, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatal(err)
	}
	rows, _ := pool.Query(t.Context(), `SELECT kind || ' ' || right(record_id::text, 1) FROM sync_changes ORDER BY record_id`)
	got, err := pgx.CollectRows(rows, pgx.RowTo[string])
	want := []string{"site 3", "vehicle_type 4", "vehicle 5", "template_version 9", "tag a"}
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("changes = %q, %v, want %q", got, err, want)
	}
	// Migration 15 gives phones more about each vehicle, and 24 about each type, so they must get both again.
	rows, _ = pool.Query(t.Context(), "SELECT kind FROM sync_changes ORDER BY revision DESC LIMIT 2")
	latest, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if want := []string{"vehicle_type", "vehicle"}; err != nil || !slices.Equal(latest, want) {
		t.Errorf("the latest changes are to %q, %v, want %q", latest, err, want)
	}
}

// Towing must stay as it was while the driver app decided by the name of the type.
func TestTowingOfOlderTypes(t *testing.T) {
	t.Parallel()
	pool := testdb.NewEmpty(t)
	conn := stdlib.OpenDBFromPool(pool)
	defer conn.Close() //nolint:errcheck // the database is dropped anyway
	provider, err := goose.NewProvider(goose.DialectPostgres, conn, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := provider.UpTo(t.Context(), 23); err != nil {
		t.Fatal(err)
	}
	// Mobile tests the same names in mobile/src/fleet/database.test.ts.
	want := []string{
		"Tractor tows", "STRAIGHT TRUCK tows", "Trailer towed", "Truck trailer towed", "Bus", "Minibus", "Bus (school)",
		"Semi tows towed", "Excavator tows towed", "Business van tows towed", "Bus_2 tows towed", "Busé",
	}
	_, err = pool.Exec(t.Context(), `
		WITH org AS (INSERT INTO orgs (id, name, created_at) VALUES (gen_random_uuid(), 'Example Freight', now()) RETURNING id)
		INSERT INTO vehicle_types (id, org_id, name, inspection_types, rule_set, created_at)
		SELECT gen_random_uuid(), org.id, regexp_replace(line, '( tows)?( towed)?$', ''), '{pre_trip}', 'none', now() FROM org, unnest($1::text[]) line`, want)
	if err != nil {
		t.Fatal(err)
	}
	if err := migrate.Up(t.Context(), pool, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatal(err)
	}
	rows, _ := pool.Query(t.Context(), `SELECT name || CASE WHEN can_tow THEN ' tows' ELSE '' END || CASE WHEN can_be_towed THEN ' towed' ELSE '' END FROM vehicle_types`)
	got, err := pgx.CollectRows(rows, pgx.RowTo[string])
	slices.Sort(got)
	slices.Sort(want)
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("types = %q, %v, want %q", got, err, want)
	}
}
