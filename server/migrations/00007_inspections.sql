-- SPDX-License-Identifier: AGPL-3.0-or-later

-- +goose Up

-- The phone creates the IDs in this file, except those of amendments. They are unique only
-- within an org, so that one org can neither block nor discover another's.

-- One trip around a vehicle and its trailers.
CREATE TABLE walkarounds (
  id uuid NOT NULL,
  org_id uuid NOT NULL,
  driver_id uuid NOT NULL,
  created_at timestamptz NOT NULL,
  PRIMARY KEY (org_id, id),
  FOREIGN KEY (org_id, driver_id) REFERENCES users (org_id, id)
);

-- The signed record is spread over this table, zone_scans, answers and signatures. The
-- hash in signatures covers all of it.
CREATE TABLE inspections (
  id uuid NOT NULL,
  org_id uuid NOT NULL,
  walkaround_id uuid NOT NULL,
  vehicle_id uuid NOT NULL,
  template_version_id uuid NOT NULL,
  phone_time_at_sync timestamptz NOT NULL,
  received_at timestamptz NOT NULL,
  -- When it was signed, corrected by the difference between the two times above.
  completed_at timestamptz NOT NULL,
  PRIMARY KEY (org_id, id),
  CONSTRAINT inspections_one_per_vehicle UNIQUE (org_id, walkaround_id, vehicle_id),
  FOREIGN KEY (org_id, walkaround_id) REFERENCES walkarounds (org_id, id),
  FOREIGN KEY (org_id, vehicle_id) REFERENCES vehicles (org_id, id),
  FOREIGN KEY (org_id, template_version_id) REFERENCES template_versions (org_id, id)
);

CREATE INDEX inspections_by_time ON inspections (org_id, completed_at, id);
CREATE INDEX inspections_by_vehicle ON inspections (org_id, vehicle_id, completed_at, id);

CREATE TABLE zone_scans (
  id uuid NOT NULL,
  org_id uuid NOT NULL,
  inspection_id uuid NOT NULL,
  zone_id uuid NOT NULL,
  method text NOT NULL CHECK (method IN ('nfc_secure', 'nfc_plain', 'qr', 'none')),
  -- The text as UTF-8. Any code can be scanned, and the text type cannot hold a zero byte.
  raw bytea,
  no_scan_reason text CHECK (no_scan_reason IN ('tag_missing', 'tag_unreadable', 'phone_no_nfc', 'other')),
  phone_time timestamptz NOT NULL,
  photo_ids uuid[] NOT NULL,
  PRIMARY KEY (org_id, id),
  CHECK ((method = 'none') = (raw IS NULL)),
  CHECK ((method = 'none') = (no_scan_reason IS NOT NULL)),
  FOREIGN KEY (org_id, inspection_id) REFERENCES inspections (org_id, id),
  FOREIGN KEY (org_id, zone_id) REFERENCES zones (org_id, id)
);

CREATE INDEX zone_scans_by_inspection ON zone_scans (org_id, inspection_id);

-- Judging a scan again adds a verdict with the next number. The highest number counts, and
-- a scan without any verdict is pending.
CREATE TABLE scan_verdicts (
  org_id uuid NOT NULL,
  scan_id uuid NOT NULL,
  number integer NOT NULL CHECK (number > 0),
  verdict text NOT NULL CHECK (verdict IN ('strong', 'basic', 'unverified', 'rejected')),
  reasons text[] NOT NULL,
  judged_at timestamptz NOT NULL,
  PRIMARY KEY (org_id, scan_id, number),
  FOREIGN KEY (org_id, scan_id) REFERENCES zone_scans (org_id, id)
);

CREATE TABLE answers (
  id uuid NOT NULL,
  org_id uuid NOT NULL,
  inspection_id uuid NOT NULL,
  component_id uuid NOT NULL,
  result text NOT NULL CHECK (result IN ('ok', 'defect', 'not_applicable')),
  defect_id uuid,
  defect_note text CHECK (defect_note <> ''),
  defect_photo_ids uuid[],
  PRIMARY KEY (org_id, id),
  UNIQUE (org_id, inspection_id, component_id),
  UNIQUE (org_id, defect_id),
  CHECK ((result = 'defect') = (defect_id IS NOT NULL)),
  CHECK ((result = 'defect') = (defect_note IS NOT NULL)),
  CHECK ((result = 'defect') = (defect_photo_ids IS NOT NULL)),
  FOREIGN KEY (org_id, inspection_id) REFERENCES inspections (org_id, id),
  FOREIGN KEY (org_id, component_id) REFERENCES components (org_id, id)
);

CREATE TABLE signatures (
  id uuid NOT NULL,
  org_id uuid NOT NULL,
  inspection_id uuid NOT NULL,
  signer_id uuid NOT NULL,
  signed_at timestamptz NOT NULL,
  statement text NOT NULL CHECK (statement <> ''),
  record_sha256 bytea NOT NULL CHECK (length(record_sha256) = 32),
  PRIMARY KEY (org_id, id),
  UNIQUE (org_id, inspection_id),
  FOREIGN KEY (org_id, inspection_id) REFERENCES inspections (org_id, id),
  FOREIGN KEY (org_id, signer_id) REFERENCES users (org_id, id)
);

CREATE TABLE amendments (
  id uuid PRIMARY KEY,
  org_id uuid NOT NULL,
  inspection_id uuid NOT NULL,
  author_id uuid NOT NULL,
  created_at timestamptz NOT NULL,
  text text NOT NULL CHECK (text <> ''),
  FOREIGN KEY (org_id, inspection_id) REFERENCES inspections (org_id, id),
  FOREIGN KEY (org_id, author_id) REFERENCES users (org_id, id)
);

CREATE INDEX amendments_by_inspection ON amendments (org_id, inspection_id);

CREATE INDEX audit_entries_by_target ON audit_entries (org_id, target_id);

GRANT SELECT, INSERT ON walkarounds, inspections, zone_scans, scan_verdicts, answers, signatures, amendments TO kilroy_app;

-- Submitted records are locked. The role was never granted these; revoking them also undoes
-- any default privileges that the database's owner set up.
REVOKE UPDATE, DELETE, TRUNCATE ON walkarounds, inspections, zone_scans, scan_verdicts, answers, signatures, amendments
  FROM kilroy_app, PUBLIC;
