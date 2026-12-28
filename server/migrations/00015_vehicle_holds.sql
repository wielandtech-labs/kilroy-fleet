-- SPDX-License-Identifier: AGPL-3.0-or-later

-- +goose Up

-- Another server can still be running. This makes its changes wait, so that phones cannot see
-- their revisions before the ones that this migration hands out at the end. It comes first,
-- because every change locks the org before anything else.
SELECT id FROM orgs ORDER BY id FOR NO KEY UPDATE;

-- A manager took the vehicle out of service, whatever its defects are.
CREATE TABLE vehicle_holds (
  id uuid NOT NULL,
  org_id uuid NOT NULL,
  vehicle_id uuid NOT NULL,
  reason text NOT NULL CHECK (reason <> ''),
  placed_by uuid NOT NULL,
  placed_at timestamptz NOT NULL,
  released_by uuid,
  released_at timestamptz,
  release_reason text CHECK (release_reason <> ''),
  PRIMARY KEY (org_id, id),
  CHECK ((released_at IS NULL) = (released_by IS NULL)),
  CHECK ((released_at IS NULL) = (release_reason IS NULL)),
  FOREIGN KEY (org_id, vehicle_id) REFERENCES vehicles (org_id, id),
  FOREIGN KEY (org_id, placed_by) REFERENCES users (org_id, id),
  FOREIGN KEY (org_id, released_by) REFERENCES users (org_id, id)
);

CREATE UNIQUE INDEX vehicle_holds_current_key ON vehicle_holds (org_id, vehicle_id) WHERE released_at IS NULL;
CREATE INDEX vehicle_holds_by_vehicle ON vehicle_holds (org_id, vehicle_id, id);

-- The rule for vehicle_status in docs/CONTRACTS.md. Nothing stores the result, so it changes in
-- the same transaction as the defects and holds that it comes from.
-- +goose StatementBegin
CREATE FUNCTION vehicle_status(org uuid, vehicle uuid) RETURNS text
LANGUAGE sql STABLE AS $$
  SELECT CASE
    WHEN EXISTS (SELECT 1 FROM vehicle_holds WHERE org_id = org AND vehicle_id = vehicle AND released_at IS NULL)
      THEN 'do_not_operate'
    ELSE coalesce((
      SELECT CASE WHEN bool_or(severity = 'safety') THEN 'do_not_operate' ELSE 'open_defects' END FROM defects
      WHERE org_id = org AND vehicle_id = vehicle AND status IN ('open', 'in_progress', 'waiting_parts')
      HAVING count(*) > 0), 'ok')
  END
$$;
-- +goose StatementEnd

-- Phones keep the status and its reasons as part of the vehicle.
-- +goose StatementBegin
CREATE FUNCTION sync_vehicle_status_changed() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
  PERFORM note_sync_change(NEW.org_id, 'vehicle', NEW.vehicle_id);
  RETURN NULL;
END
$$;
-- +goose StatementEnd

CREATE TRIGGER sync_changed AFTER INSERT OR UPDATE ON vehicle_holds
  FOR EACH ROW EXECUTE FUNCTION sync_vehicle_status_changed();
CREATE TRIGGER sync_added AFTER INSERT ON defects
  FOR EACH ROW EXECUTE FUNCTION sync_vehicle_status_changed();
CREATE TRIGGER sync_changed AFTER UPDATE ON defects
  FOR EACH ROW WHEN (OLD.status <> NEW.status OR OLD.severity <> NEW.severity)
  EXECUTE FUNCTION sync_vehicle_status_changed();

-- Every vehicle has more to send now.
UPDATE sync_changes SET revision = nextval('sync_revision_seq') WHERE kind = 'vehicle';

-- A hold stays on record. The role was never granted these; revoking them also undoes any
-- default privileges that the database's owner set up. This comes first, because it would take
-- back the grant of single columns too.
REVOKE UPDATE, DELETE, TRUNCATE ON vehicle_holds FROM kilroy_app, PUBLIC;
GRANT SELECT, INSERT ON vehicle_holds TO kilroy_app;
GRANT UPDATE (released_by, released_at, release_reason) ON vehicle_holds TO kilroy_app;
