-- SPDX-License-Identifier: AGPL-3.0-or-later

-- +goose Up

-- Another server can still be running. This makes its changes wait, so that phones cannot see
-- their revisions before the ones that this migration hands out at the end.
SELECT id FROM orgs ORDER BY id FOR NO KEY UPDATE;

-- A driver's signature that they reviewed the last report of a vehicle. The phone creates the ID.
-- The hash covers the first group of columns and the defects in the next table.
CREATE TABLE report_reviews (
  id uuid NOT NULL,
  org_id uuid NOT NULL,
  vehicle_id uuid NOT NULL,
  -- The phone can have shown a report that arrives later, or never, so there is no foreign key.
  report_id uuid NOT NULL,
  amendment_ids uuid[] NOT NULL,
  fleet_synced_at timestamptz NOT NULL,
  signer_id uuid NOT NULL,
  signed_at timestamptz NOT NULL,
  statement text NOT NULL CHECK (statement <> ''),

  record_sha256 bytea NOT NULL CHECK (length(record_sha256) = 32),
  phone_time_at_sync timestamptz NOT NULL,
  received_at timestamptz NOT NULL,
  -- When it was signed, corrected by the difference between the two times above.
  reviewed_at timestamptz NOT NULL,
  PRIMARY KEY (org_id, id),
  FOREIGN KEY (org_id, vehicle_id) REFERENCES vehicles (org_id, id),
  FOREIGN KEY (org_id, signer_id) REFERENCES users (org_id, id)
);

CREATE INDEX report_reviews_by_report ON report_reviews (org_id, report_id);

-- The defects that the driver saw, as they were at a revision. The phone does not know the
-- revision of a defect that it had not sent yet, and the server may not know the defect.
CREATE TABLE report_review_defects (
  org_id uuid NOT NULL,
  review_id uuid NOT NULL,
  defect_id uuid NOT NULL,
  revision integer CHECK (revision > 0),
  PRIMARY KEY (org_id, review_id, defect_id),
  FOREIGN KEY (org_id, review_id) REFERENCES report_reviews (org_id, id)
);

-- Whatever the code does, only a review can close a defect.
ALTER TABLE defect_events ADD COLUMN review_id uuid,
  ADD CONSTRAINT defect_events_closed_is_reviewed CHECK ((status IS NOT DISTINCT FROM 'closed') = (review_id IS NOT NULL)),
  ADD FOREIGN KEY (org_id, review_id, defect_id) REFERENCES report_review_defects (org_id, review_id, defect_id);

-- Phones keep the last report as part of the vehicle. Its defects have triggers already.
CREATE TRIGGER sync_added AFTER INSERT ON inspections
  FOR EACH ROW EXECUTE FUNCTION sync_vehicle_status_changed();

-- +goose StatementBegin
CREATE FUNCTION sync_report_amended() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
  PERFORM note_sync_change(org_id, 'vehicle', vehicle_id) FROM inspections
  WHERE org_id = NEW.org_id AND id = NEW.inspection_id;
  RETURN NULL;
END
$$;
-- +goose StatementEnd

CREATE TRIGGER sync_added AFTER INSERT ON amendments
  FOR EACH ROW EXECUTE FUNCTION sync_report_amended();

-- Every vehicle has more to send now.
UPDATE sync_changes SET revision = nextval('sync_revision_seq') WHERE kind = 'vehicle';

-- Signed records are locked. The role was never granted these; revoking them also undoes any
-- default privileges that the database's owner set up.
REVOKE UPDATE, DELETE, TRUNCATE ON report_reviews, report_review_defects FROM kilroy_app, PUBLIC;
GRANT SELECT, INSERT ON report_reviews, report_review_defects TO kilroy_app;
