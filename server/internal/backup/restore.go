// SPDX-License-Identifier: AGPL-3.0-or-later

package backup

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/migrate"
)

// ErrNotEmpty means that a restore would mix two servers' records.
var ErrNotEmpty = errors.New("the database is not empty, and a backup can only be restored into an empty one")

// Restored says what a restore did.
type Restored struct {
	CreatedAt time.Time // when the backup was made
	Photos    int
	Lost      int  // photos that were already lost before the backup
	TagKeys   bool // whether the backup holds the master keys for tags
}

// Restore reads a backup into an empty database and the photo storage. It changes the database
// last, in one transaction, once the whole file has turned out to be good. So after an error, the
// same command can run again.
func (s Store) Restore(ctx context.Context, from io.Reader) (Restored, error) {
	if empty, err := s.isEmpty(ctx); err != nil {
		return Restored{}, err
	} else if !empty {
		return Restored{}, ErrNotEmpty
	}

	file := newReader(from)
	var head header
	if err := file.next(); err != nil {
		return Restored{}, err
	}
	if file.name != headerName {
		return Restored{}, ErrInvalid
	}
	if err := file.json(&head); err != nil {
		return Restored{}, err
	}
	newest, err := migrate.Newest()
	if err != nil {
		return Restored{}, err
	}
	if head.Format > format || head.SchemaVersion > newest {
		return Restored{}, fmt.Errorf("%w: version %s. Restore it with that version or a newer one", ErrNewer, head.Version)
	}

	database, err := os.CreateTemp("", "kilroy-database-*")
	if err != nil {
		return Restored{}, err
	}
	defer func() { _ = database.Close(); _ = os.Remove(database.Name()) }()

	result := Restored{CreatedAt: head.CreatedAt}
	found := map[string]bool{}
	for {
		if err := file.next(); err != nil {
			return Restored{}, err
		}
		if file.name == footerName {
			break
		}
		if found[file.name] {
			return Restored{}, ErrInvalid
		}
		switch file.name {
		case databaseName:
			found[databaseName] = true
			err = file.copyTo(database)
		case tagKeysName:
			// Whoever restores decides where they belong. They are never shown.
			found[tagKeysName], result.TagKeys = true, true
			err = file.copyTo(io.Discard)
		default:
			key, ok := parsePhotoName(file.name)
			if !ok {
				return Restored{}, ErrInvalid
			}
			var content []byte
			if content, err = file.content(); err == nil {
				err = s.Photos.Put(ctx, key, content)
			}
			result.Photos++
		}
		if err != nil {
			return Restored{}, err
		}
	}
	sum := hexOf(file.hash.Sum(nil))
	var last footer
	if err := file.json(&last); err != nil {
		return Restored{}, err
	}
	if last.SHA256 != sum || last.Photos != result.Photos || !found[databaseName] {
		return Restored{}, ErrInvalid
	}
	result.Lost = len(last.Lost)

	if _, err := database.Seek(0, io.SeekStart); err != nil {
		return Restored{}, err
	}
	if err := s.load(ctx, head, database); err != nil {
		return Restored{}, fmt.Errorf("fill the database: %w", err)
	}
	return result, nil
}

func (s Store) isEmpty(ctx context.Context) (bool, error) {
	var empty bool
	err := s.Pool.QueryRow(ctx, `SELECT NOT EXISTS (
		SELECT FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname NOT IN ('pg_catalog', 'information_schema') AND n.nspname !~ '^pg_(toast|temp)')`).Scan(&empty)
	return empty, err
}

// Roles are not part of a database, so its copy does not bring them. This is the same as in the
// first migration.
const beforeLoad = `BEGIN;
DO $$
BEGIN
  CREATE ROLE kilroy_app NOLOGIN;
  IF NOT (SELECT rolsuper FROM pg_roles WHERE rolname = current_user) THEN
    GRANT kilroy_app TO CURRENT_USER;
  END IF;
EXCEPTION WHEN duplicate_object OR unique_violation THEN
  NULL;
END
$$;
`

// The time since the backup is lost, which some records must not ignore. The copy leaves no
// search path behind.
const afterLoad = `
-- Phones have seen revisions that the server will hand out again, so they must get everything anew.
UPDATE public.orgs SET sync_epoch = gen_random_uuid();
-- Sessions and links that ended after the backup must not work again.
DELETE FROM public.sessions;
DELETE FROM public.password_resets;
-- Nobody knows whether these emails went out after the backup, and no email is sent twice.
UPDATE public.email_deliveries SET status = 'unknown' WHERE status IN ('pending', 'sending');
UPDATE public.events SET alert = NULL WHERE dispatched_at IS NULL;
`

// pauseVersion is the migration that added orgs.restored_backup_at. For an older backup, that
// migration itself pauses the removal, because of the audit entry.
const pauseVersion = 23

// pause returns the SQL that keeps the server from removing old records until an admin has looked
// at the retention setting and the legal holds. If nobody has since an earlier restore, the
// changes after that backup are still missing too, so its time stays.
func pause(head header) string {
	return fmt.Sprintf("UPDATE public.orgs SET restored_backup_at = coalesce(restored_backup_at, '%s');\n", head.CreatedAt.UTC().Format(time.RFC3339Nano))
}

// load runs everything in one transaction. If the input ends early, it is never committed.
func (s Store) load(ctx context.Context, head header, compressed io.Reader) error {
	dump, err := gzip.NewReader(compressed)
	if err != nil {
		return err
	}
	last, err := s.auditEntries(head)
	if err != nil {
		return err
	}
	if head.SchemaVersion >= pauseVersion {
		last += pause(head)
	}
	cmd, err := postgresTool(ctx, s.Pool.Config().ConnString(), "psql", "--no-psqlrc", "--quiet", "--output="+os.DevNull,
		"--set=ON_ERROR_STOP=1", "--set=VERBOSITY=terse", "--set=SHOW_CONTEXT=never") // which could show a record
	if err != nil {
		return err
	}
	return runTool(cmd, io.MultiReader(strings.NewReader(beforeLoad), dump, strings.NewReader(afterLoad+last+"COMMIT;\n")), io.Discard)
}

// auditEntries returns the SQL that notes the restore in the log of each org. Every value in it
// is an ID, a time or a constant.
func (s Store) auditEntries(head header) (string, error) {
	var sql strings.Builder
	for _, org := range head.OrgIDs {
		id, err := uuid.NewV7()
		if err != nil {
			return "", err
		}
		after, err := json.Marshal(map[string]time.Time{"backup_created_at": head.CreatedAt.UTC()})
		if err != nil {
			return "", err
		}
		fmt.Fprintf(&sql, `INSERT INTO public.audit_entries (id, org_id, at, actor_kind, action, target_kind, target_id, after)
VALUES ('%s', '%s', '%s', 'command_line', 'backup.restored', 'org', '%[2]s', '%[4]s');
`, id, org, s.Clock.Now().UTC().Format(time.RFC3339Nano), after)
	}
	return sql.String(), nil
}
