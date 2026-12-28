-- SPDX-License-Identifier: AGPL-3.0-or-later

-- +goose Up

-- When the person last entered their password on this device. An older server that still runs
-- does not fill it in, which counts as never.
ALTER TABLE sessions ADD COLUMN confirmed_at timestamptz;

-- A signed statement that a defect was repaired, or did not need to be. The hash covers this
-- row, what the defect says about its vehicle and component, and every event before
-- event_number, which is the event that resolved the defect.
CREATE TABLE certifications (
  id uuid PRIMARY KEY,
  org_id uuid NOT NULL,
  defect_id uuid NOT NULL,
  event_number integer NOT NULL CHECK (event_number > 1),
  kind text NOT NULL CHECK (kind IN ('repaired', 'repair_unnecessary')),
  reason text CHECK (reason <> ''),
  -- The text that the signer saw, because the wording can change.
  statement text NOT NULL CHECK (statement <> ''),
  statement_version integer NOT NULL CHECK (statement_version > 0),
  signer_id uuid NOT NULL,
  signed_at timestamptz NOT NULL,
  record_sha256 bytea NOT NULL CHECK (length(record_sha256) = 32),
  UNIQUE (org_id, defect_id, event_number, id),
  CHECK ((kind = 'repair_unnecessary') = (reason IS NOT NULL)),
  FOREIGN KEY (org_id, defect_id) REFERENCES defects (org_id, id),
  FOREIGN KEY (org_id, signer_id) REFERENCES users (org_id, id)
);

-- Whatever the code does, only an event with its own certification can resolve a defect.
ALTER TABLE defect_events ADD COLUMN certification_id uuid,
  ADD CONSTRAINT defect_events_resolved_is_certified CHECK ((status IS NOT DISTINCT FROM 'resolved') = (certification_id IS NOT NULL)),
  ADD FOREIGN KEY (org_id, defect_id, number, certification_id) REFERENCES certifications (org_id, defect_id, event_number, id);

-- Signed records are locked. The role was never granted these; revoking them also undoes any
-- default privileges that the database's owner set up.
REVOKE UPDATE, DELETE, TRUNCATE ON certifications FROM kilroy_app, PUBLIC;

GRANT SELECT, INSERT ON certifications TO kilroy_app;
