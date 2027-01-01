// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build integration

package backup_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"log/slog"
	"net"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/postgres"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/access"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/backup"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/clock"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/migrate"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/photos"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/photos/storage"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/retention"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/testdb"
	"github.com/wielandtech-labs/kilroy-fleet/server/migrations"
)

var (
	madeAt     = time.Date(2026, 12, 30, 4, 0, 0, 0, time.UTC)
	restoredAt = madeAt.Add(24 * time.Hour)
	photo      = storage.Key{OrgID: id(1), ObjectID: id(0xa)}
	content    = []byte("a picture")
)

func id(last byte) uuid.UUID {
	return uuid.UUID{0: 1, 6: 0x70, 8: 0x80, 15: last}
}

func TestBackupAndRestore(t *testing.T) {
	testdb.Tools(t)
	from := server(t, empty(t), madeAt)
	fill(t, from)
	before := rows(t, from.Pool, records)

	var file bytes.Buffer
	if err := from.Write(t.Context(), &file, "1:key\n"); err != nil {
		t.Fatal(err)
	}
	if err := from.Audit(t.Context(), true); err != nil {
		t.Fatal(err)
	}

	// Its own container, like a new computer, where a hosting company gives no superuser.
	to := server(t, otherOwner(t), restoredAt)
	done, err := to.Restore(t.Context(), bytes.NewReader(file.Bytes()))
	if want := (backup.Restored{CreatedAt: madeAt, Photos: 1, TagKeys: true}); err != nil || done != want {
		t.Fatalf("Restore() = %+v, %v, want %+v", done, err, want)
	}
	if after := rows(t, to.Pool, records); !slices.Equal(after, before) {
		t.Errorf("the restored records are\n%q, want\n%q", after, before)
	}
	if got, err := to.Photos.Get(t.Context(), photo); err != nil || !bytes.Equal(got, content) {
		t.Errorf("the restored photo is %q, %v", got, err)
	}

	// What must not be as before.
	got := rows(t, to.Pool, `
		SELECT 'new epoch ' || (sync_epoch <> '`+id(9).String()+`') FROM orgs
		UNION ALL SELECT 'sessions ' || count(*) FROM sessions
		UNION ALL SELECT 'reset links ' || count(*) FROM password_resets
		UNION ALL SELECT 'emails ' || string_agg(status, ' ' ORDER BY user_id) FROM email_deliveries
		UNION ALL SELECT 'undispatched ' || count(alert) FROM events WHERE dispatched_at IS NULL
		UNION ALL SELECT concat_ws(' ', action, actor_kind, target_kind, target_id = org_id, at, after) FROM audit_entries`)
	want := []string{
		"new epoch true", "sessions 0", "reset links 0", "emails sent unknown", "undispatched 0",
		`backup.restored command_line org t 2026-12-31 04:00:00+00 {"backup_created_at": "2026-12-30T04:00:00Z"}`,
	}
	if !slices.Equal(got, want) {
		t.Errorf("after the restore:\n%q, want\n%q", got, want)
	}

	// The server can work with it, and its role has no more rights than before.
	app := testdb.AsApp(t, to.Pool)
	if pending, err := migrate.Pending(t.Context(), app); err != nil || pending {
		t.Errorf("Pending() = %v, %v", pending, err)
	}
	_, err = app.Exec(t.Context(), "DELETE FROM audit_entries")
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); !ok || pgErr.Code != "42501" {
		t.Errorf("deleting audit entries as the server: %v, want a refusal", err)
	}
	if err := migrate.Up(t.Context(), to.Pool, slog.New(slog.DiscardHandler)); err != nil {
		t.Error(err)
	}

	if _, err := to.Restore(t.Context(), bytes.NewReader(file.Bytes())); !errors.Is(err, backup.ErrNotEmpty) {
		t.Errorf("a second restore: %v, want ErrNotEmpty", err)
	}
	if got := rows(t, from.Pool, "SELECT action || after FROM audit_entries"); !slices.Equal(got, []string{`backup.created{"includes_tag_keys": true}`}) {
		t.Errorf("the log of the old server has %q", got)
	}
}

// A backup that cannot be restored as a whole changes nothing, so another one can follow.
func TestRestoreIsAllOrNothing(t *testing.T) {
	testdb.Tools(t)
	from := server(t, empty(t), madeAt)
	fill(t, from)
	var file bytes.Buffer
	if err := from.Write(t.Context(), &file, ""); err != nil {
		t.Fatal(err)
	}
	whole := file.Bytes()
	damaged := bytes.Clone(whole)
	damaged[bytes.Index(whole, []byte("database.sql.gz"))+2048] ^= 1

	to := server(t, empty(t), restoredAt)
	for _, tt := range []struct {
		name string
		file []byte
		want error
	}{
		{"cut off", whole[:len(whole)*3/4], backup.ErrInvalid},
		{"without its end", whole[:bytes.Index(whole, []byte("complete.json"))], backup.ErrInvalid},
		{"damaged", damaged, backup.ErrInvalid},
		{"another file", []byte("PK"), backup.ErrInvalid},
		{"empty", nil, backup.ErrInvalid},
		{"newer format", bytes.Replace(whole, []byte(`"format": 1`), []byte(`"format": 9`), 1), backup.ErrNewer},
		{"newer database", newer(t, from), backup.ErrNewer},
	} {
		if _, err := to.Restore(t.Context(), bytes.NewReader(tt.file)); !errors.Is(err, tt.want) {
			t.Errorf("%s: %v, want %v", tt.name, err, tt.want)
		}
	}
	// Postgres itself stops in the middle.
	broken := server(t, empty(t), restoredAt)
	if _, err := broken.Pool.Exec(t.Context(), "CREATE FUNCTION vehicle_status(uuid, uuid) RETURNS text LANGUAGE sql AS 'SELECT NULL'"); err != nil {
		t.Fatal(err)
	}
	if _, err := broken.Restore(t.Context(), bytes.NewReader(whole)); err == nil {
		t.Error("restored into a database with a function in the way")
	}
	if got := rows(t, broken.Pool, "SELECT count(*)::text FROM pg_tables WHERE schemaname = 'public'"); got[0] != "0" {
		t.Errorf("a failed restore left %s tables", got[0])
	}
	if _, err := to.Restore(t.Context(), bytes.NewReader(whole)); err != nil {
		t.Errorf("the good backup afterwards: %v", err)
	}
}

// A legal hold that was placed after the backup is lost, so the job must wait for an admin.
func TestRestorePausesRemoval(t *testing.T) {
	testdb.Tools(t)
	for _, tt := range []struct {
		name    string
		version int64
	}{
		{"backup of this version", 0},
		{"backup from before the pause existed", 22},
	} {
		t.Run(tt.name, func(t *testing.T) {
			from := server(t, empty(t), madeAt)
			migrateTo(t, from.Pool, tt.version)
			_, err := from.Pool.Exec(t.Context(), strings.NewReplacer("#1", id(1).String(), "#2", id(2).String(), "#3", id(3).String(),
				"#4", id(4).String(), "#5", id(5).String(), "#6", id(6).String(), "#7", id(7).String()).Replace(`
				INSERT INTO orgs (id, name, created_at, sync_epoch, keep_months) VALUES ('#1', 'Pieper', '2026-01-01Z', '#1', 4);
				INSERT INTO users (id, org_id, name, email, created_at) VALUES ('#2', '#1', 'Zoë', 'zoe@example.com', '2026-01-01Z');
				INSERT INTO sites (id, org_id, name, time_zone, created_at) VALUES ('#3', '#1', 'North', 'UTC', '2026-01-01Z');
				INSERT INTO vehicle_types (id, org_id, name, inspection_types, rule_set, created_at) VALUES ('#4', '#1', 'Truck', '{pre_trip}', 'none', '2026-01-01Z');
				INSERT INTO vehicles (id, org_id, unit_number, type_id, site_id, vin, meter_unit, status, created_at)
					VALUES ('#5', '#1', 'T-1', '#4', '#3', '1M8GDM9AXKP042788', 'mi', 'active', '2026-01-01Z');
				INSERT INTO expected_inspections (id, org_id, vehicle_id, inspection_type, day, site_id, time_zone, deadline_at, grace_ends_at) VALUES
					('#6', '#1', '#5', 'pre_trip', '2026-01-10', '#3', 'UTC', '2026-01-10Z', '2026-01-10Z'),
					('#7', '#1', '#5', 'pre_trip', '2026-02-10', '#3', 'UTC', '2026-02-10Z', '2026-02-10Z')`))
			if err != nil {
				t.Fatal(err)
			}

			first := server(t, empty(t), restoredAt)
			move(t, from, first)
			records := removal(t, first)
			none, admin := retention.Counts{}, access.Actor{OrgID: id(1), UserID: id(2)}
			removes := func(what string, want retention.Counts) {
				t.Helper()
				if got, err := records.RemoveExpired(t.Context()); err != nil || got != want {
					t.Errorf("%s: removed %+v, %v; want %+v", what, got, err, want)
				}
			}
			paused := func(what string, since *time.Time) retention.Setting {
				t.Helper()
				got, err := records.Get(t.Context(), id(1))
				if err != nil || (got.RestoredBackupAt == nil) != (since == nil) || since != nil && !got.RestoredBackupAt.Equal(*since) {
					t.Errorf("%s: paused since %v, %v; want %v", what, got.RestoredBackupAt, err, since)
				}
				return got
			}
			removes("after the restore", none)
			paused("after the restore", &madeAt)

			// Nobody confirmed anything before the next restore, so what was lost first still counts.
			first.Clock = clock.NewFake(restoredAt.Add(time.Hour))
			second := server(t, empty(t), restoredAt.Add(2*time.Hour))
			move(t, first, second)
			records = removal(t, second)
			removes("after the second restore", none)
			paused("after the second restore", &madeAt)

			day := time.Date(2026, 2, 10, 0, 0, 0, 0, time.UTC)
			if _, err := records.PlaceHold(t.Context(), admin, retention.Scope{FromDay: &day, ToDay: &day}, "Claim"); err != nil {
				t.Fatal(err)
			}
			removes("with the legal hold", none)
			next := paused("with the legal hold", &madeAt).Next
			if _, err := records.Resume(t.Context(), admin, next); err != nil {
				t.Fatal(err)
			}
			paused("once confirmed", nil)
			removes("once confirmed", retention.Counts{ExpectedInspections: 1})
			if got := rows(t, second.Pool, "SELECT day::text FROM expected_inspections"); !slices.Equal(got, []string{"2026-02-10"}) {
				t.Errorf("the days left are %q, want the one under the legal hold", got)
			}

			// What was confirmed before a backup stays confirmed, but another restore pauses again.
			second.Clock = clock.NewFake(restoredAt.Add(3 * time.Hour))
			third := server(t, empty(t), restoredAt.Add(4*time.Hour))
			move(t, second, third)
			records = removal(t, third)
			paused("after the third restore", new(restoredAt.Add(3*time.Hour)))
		})
	}
}

// migrateTo applies the migrations up to a version, or all of them for 0.
func migrateTo(t *testing.T, pool *pgxpool.Pool, version int64) {
	t.Helper()
	if version == 0 {
		if err := migrate.Up(t.Context(), pool, slog.New(slog.DiscardHandler)); err != nil {
			t.Fatal(err)
		}
		return
	}
	database := stdlib.OpenDBFromPool(pool)
	defer func() { _ = database.Close() }()
	provider, err := goose.NewProvider(goose.DialectPostgres, database, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := provider.UpTo(t.Context(), version); err != nil {
		t.Fatal(err)
	}
}

// move restores a new backup of one server on another, and prepares its database as in the guide.
func move(t *testing.T, from, to backup.Store) {
	t.Helper()
	var file bytes.Buffer
	if err := from.Write(t.Context(), &file, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := to.Restore(t.Context(), &file); err != nil {
		t.Fatal(err)
	}
	migrateTo(t, to.Pool, 0)
}

func removal(t *testing.T, s backup.Store) retention.Store {
	t.Helper()
	pool := testdb.AsApp(t, s.Pool)
	return retention.Store{Pool: pool, Clock: s.Clock, Photos: photos.Store{Pool: pool, Clock: s.Clock, Storage: s.Photos}}
}

func TestLostPhotos(t *testing.T) {
	testdb.Tools(t)
	from := server(t, empty(t), madeAt)
	fill(t, from)
	missing := id(0xb)
	if _, err := from.Pool.Exec(t.Context(), `INSERT INTO photos (id, org_id, object_id, uploader_id, received_sha256, stored_sha256, first_sent_at, last_sent_at, stored_at)
		SELECT $1, org_id, $1, uploader_id, received_sha256, stored_sha256, first_sent_at, last_sent_at, stored_at FROM photos`, missing); err != nil {
		t.Fatal(err)
	}
	var file bytes.Buffer
	if err := from.Write(t.Context(), &file, ""); !errors.Is(err, backup.ErrPhotosLost) {
		t.Errorf("Write() = %v, want ErrPhotosLost", err)
	}
	done, err := server(t, empty(t), restoredAt).Restore(t.Context(), &file)
	if err != nil || done.Photos != 1 || done.Lost != 1 {
		t.Errorf("Restore() = %+v, %v", done, err)
	}
}

func server(t *testing.T, pool *pgxpool.Pool, now time.Time) backup.Store {
	t.Helper()
	photos, err := storage.NewDisk(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return backup.Store{Pool: pool, Photos: photos, Clock: clock.NewFake(now), Logger: slog.New(slog.DiscardHandler), Version: "1.2.3"}
}

const records = `
	SELECT concat_ws(' ', o.name, u.id, u.name, u.email, r.role) FROM orgs o JOIN users u ON u.org_id = o.id JOIN user_roles r ON r.user_id = u.id
	UNION ALL SELECT concat_ws(' ', id, object_id, encode(stored_sha256, 'hex')) FROM photos
	UNION ALL SELECT payload::text FROM events
	UNION ALL SELECT concat_ws(' ', kind, record_id, revision) FROM sync_changes
	UNION ALL SELECT 'next ' || last_value FROM sync_revision_seq ORDER BY 1`

func fill(t *testing.T, s backup.Store) {
	t.Helper()
	if err := migrate.Up(t.Context(), s.Pool, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatal(err)
	}
	hash := sha256.Sum256(content)
	_, err := s.Pool.Exec(t.Context(), strings.NewReplacer("#1", id(1).String(), "#2", id(2).String(), "#3", id(3).String(),
		"#4", id(4).String(), "#5", id(5).String(), "#6", id(6).String(), "#9", id(9).String(), "#a", id(0xa).String()).Replace(`
		INSERT INTO orgs (id, name, created_at, sync_epoch) VALUES ('#1', E'Pieper & Söhne\\ ''GmbH''', '2026-12-01Z', '#9');
		INSERT INTO users (id, org_id, name, email, created_at) VALUES ('#2', '#1', 'Zoë', 'zoe@example.com', '2026-12-01Z'), ('#3', '#1', 'Sam', 'sam@example.com', '2026-12-01Z');
		INSERT INTO user_roles (org_id, user_id, role) VALUES ('#1', '#2', 'admin'), ('#1', '#3', 'driver');
		INSERT INTO sites (id, org_id, name, time_zone, created_at) VALUES ('#4', '#1', 'North', 'UTC', '2026-12-01Z');
		INSERT INTO sessions (id, org_id, user_id, kind, name, created_at, last_seen_at, expires_at, token_hash)
			VALUES ('#5', '#1', '#2', 'browser', 'Firefox', '2026-12-01Z', '2026-12-01Z', '2027-12-01Z', 'x');
		INSERT INTO password_resets (org_id, user_id, token_hash, expires_at) VALUES ('#1', '#3', 'x', '2027-12-01Z');
		INSERT INTO events (id, org_id, type, site_id, alert, at, payload, dispatched_at) VALUES
			('#5', '#1', 'hold.placed', '#4', 'hold', '2026-12-02Z', '{ "kept":  "as it is" }', '2026-12-02Z'),
			('#6', '#1', 'hold.placed', '#4', 'hold', '2026-12-02Z', '{}', NULL);
		INSERT INTO email_deliveries (org_id, event_id, user_id, status, updated_at) VALUES
			('#1', '#5', '#2', 'sent', '2026-12-02Z'), ('#1', '#5', '#3', 'pending', '2026-12-02Z');
	`))
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.Pool.Exec(t.Context(), `INSERT INTO photos (id, org_id, object_id, uploader_id, received_sha256, stored_sha256, first_sent_at, last_sent_at, stored_at)
		VALUES ($1, $2, $1, $3, $4, $4, $5, $5, $5)`, photo.ObjectID, photo.OrgID, id(2), hash[:], madeAt)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Photos.Put(t.Context(), photo, content); err != nil {
		t.Fatal(err)
	}
}

// newer returns a backup of a database that a later version has migrated.
func newer(t *testing.T, s backup.Store) []byte {
	t.Helper()
	if _, err := s.Pool.Exec(t.Context(), "INSERT INTO goose_db_version (version_id, is_applied) VALUES (99999, true)"); err != nil {
		t.Fatal(err)
	}
	var file bytes.Buffer
	if err := s.Write(t.Context(), &file, ""); err != nil {
		t.Fatal(err)
	}
	return file.Bytes()
}

// empty returns a pool that was made from an address, as in the command. The tools need that address.
func empty(t *testing.T) *pgxpool.Pool {
	t.Helper()
	pool, err := pgxpool.New(t.Context(), testdb.URL(testdb.NewEmpty(t)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func otherOwner(t *testing.T) *pgxpool.Pool {
	t.Helper()
	container, err := postgres.Run(t.Context(), testdb.Image, postgres.BasicWaitStrategies())
	testcontainers.CleanupContainer(t, container)
	if err != nil {
		t.Fatalf("start Postgres: %v", err)
	}
	address, err := container.ConnectionString(t.Context(), "sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	super, err := pgx.Connect(t.Context(), address)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = super.Close(context.WithoutCancel(t.Context())) }()
	for _, sql := range []string{"CREATE ROLE hosted LOGIN CREATEROLE PASSWORD 'p@ss'", "CREATE DATABASE hosted OWNER hosted"} {
		if _, err := super.Exec(t.Context(), sql); err != nil {
			t.Fatal(err)
		}
	}
	c := super.Config()
	pool, err := pgxpool.New(t.Context(), "postgres://hosted:p%40ss@"+net.JoinHostPort(c.Host, strconv.Itoa(int(c.Port)))+"/hosted?sslmode=disable&pool_max_conns=4")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func rows(t *testing.T, pool *pgxpool.Pool, sql string) []string {
	t.Helper()
	found, _ := pool.Query(t.Context(), sql)
	lines, err := pgx.CollectRows(found, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	return lines
}
