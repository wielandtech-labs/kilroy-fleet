-- SPDX-License-Identifier: AGPL-3.0-or-later

-- +goose Up

-- The latest change of each record that phones keep for working offline. A phone remembers
-- the last revision it has seen, and asks for the records with a later one.
CREATE SEQUENCE sync_revision_seq;

CREATE TABLE sync_changes (
  org_id uuid NOT NULL REFERENCES orgs (id),
  kind text NOT NULL CHECK (kind IN ('site', 'vehicle_type', 'vehicle', 'template_version', 'tag')),
  record_id uuid NOT NULL,
  revision bigint NOT NULL,
  PRIMARY KEY (org_id, kind, record_id),
  UNIQUE (org_id, revision)
);

-- Part of every cursor. Phones that have another one get everything again. Change it after the
-- database was restored from a backup, because revisions that phones have seen come again then.
ALTER TABLE orgs ADD COLUMN sync_epoch uuid NOT NULL DEFAULT gen_random_uuid();

-- Triggers keep it, so that no way of changing a record can forget to.
-- +goose StatementBegin
CREATE FUNCTION note_sync_change(org uuid, changed_kind text, changed_id uuid) RETURNS void
LANGUAGE plpgsql AS $$
BEGIN
  -- Changes to one org are committed in the order of their revisions. Otherwise a phone could
  -- see a later one first, and then never ask for the earlier one.
  PERFORM 1 FROM orgs WHERE id = org FOR NO KEY UPDATE;
  INSERT INTO sync_changes (org_id, kind, record_id, revision)
  VALUES (org, changed_kind, changed_id, nextval('sync_revision_seq'))
  ON CONFLICT (org_id, kind, record_id) DO UPDATE SET revision = excluded.revision;
END
$$;
-- +goose StatementEnd

-- Its argument is the kind of record.
-- +goose StatementBegin
CREATE FUNCTION sync_record_changed() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
  PERFORM note_sync_change(NEW.org_id, TG_ARGV[0], NEW.id);
  RETURN NULL;
END
$$;
-- +goose StatementEnd

-- A new version also changes the one before, which is no longer the current one.
-- +goose StatementBegin
CREATE FUNCTION sync_template_published() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
  PERFORM note_sync_change(org_id, 'template_version', id) FROM template_versions
  WHERE org_id = NEW.org_id AND type_id = NEW.type_id AND inspection_type = NEW.inspection_type
    AND number IN (NEW.number, NEW.number - 1);
  RETURN NULL;
END
$$;
-- +goose StatementEnd

-- Phones only keep tags that are in a zone, so a tag changes for them when its place does.
-- +goose StatementBegin
CREATE FUNCTION sync_tag_placed() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
  PERFORM note_sync_change(NEW.org_id, 'tag', NEW.tag_id);
  RETURN NULL;
END
$$;
-- +goose StatementEnd

CREATE TRIGGER sync_changed AFTER INSERT OR UPDATE ON sites
  FOR EACH ROW EXECUTE FUNCTION sync_record_changed('site');
CREATE TRIGGER sync_changed AFTER INSERT OR UPDATE ON vehicle_types
  FOR EACH ROW EXECUTE FUNCTION sync_record_changed('vehicle_type');
CREATE TRIGGER sync_changed AFTER INSERT OR UPDATE ON vehicles
  FOR EACH ROW EXECUTE FUNCTION sync_record_changed('vehicle');
CREATE TRIGGER sync_changed AFTER INSERT ON template_versions
  FOR EACH ROW EXECUTE FUNCTION sync_template_published();
CREATE TRIGGER sync_changed AFTER INSERT OR UPDATE ON tag_assignments
  FOR EACH ROW EXECUTE FUNCTION sync_tag_placed();

-- What a phone would keep today.
INSERT INTO sync_changes (org_id, kind, record_id, revision)
SELECT org_id, kind, id, nextval('sync_revision_seq') FROM (
  SELECT org_id, 'site' AS kind, id FROM sites
  UNION ALL
  SELECT org_id, 'vehicle_type', id FROM vehicle_types
  UNION ALL
  SELECT org_id, 'vehicle', id FROM vehicles WHERE status = 'active'
  UNION ALL
  (SELECT DISTINCT ON (org_id, type_id, inspection_type) org_id, 'template_version', id FROM template_versions
   ORDER BY org_id, type_id, inspection_type, number DESC)
  UNION ALL
  SELECT org_id, 'tag', tag_id FROM tag_assignments WHERE ended_at IS NULL
) existing;

GRANT USAGE ON SEQUENCE sync_revision_seq TO kilroy_app;
GRANT SELECT, INSERT, UPDATE ON sync_changes TO kilroy_app;
