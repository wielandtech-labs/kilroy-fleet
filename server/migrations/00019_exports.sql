-- SPDX-License-Identifier: AGPL-3.0-or-later

-- +goose Up

-- Files with the inspections of a vehicle, which a job makes. They can be made again, so they are
-- kept only for a while.
CREATE TABLE exports (
  id uuid NOT NULL,
  org_id uuid NOT NULL,
  vehicle_id uuid NOT NULL,
  format text NOT NULL CHECK (format IN ('pdf', 'csv')),
  from_day date NOT NULL,
  to_day date NOT NULL CHECK (to_day >= from_day),
  requested_by uuid NOT NULL,
  requested_at timestamptz NOT NULL,
  status text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'ready', 'failed')),
  -- Null while the export is pending.
  expires_at timestamptz,
  file_name text,
  inspections integer,
  -- Null again once the export has expired.
  content bytea,
  PRIMARY KEY (org_id, id),
  FOREIGN KEY (org_id, vehicle_id) REFERENCES vehicles (org_id, id),
  FOREIGN KEY (org_id, requested_by) REFERENCES users (org_id, id),
  CHECK ((status = 'pending') = (expires_at IS NULL)),
  CHECK ((status = 'ready') = (file_name IS NOT NULL AND inspections IS NOT NULL)),
  CHECK (content IS NULL OR status = 'ready')
);

GRANT SELECT, INSERT, DELETE ON exports TO kilroy_app;
GRANT UPDATE (status, expires_at, file_name, inspections, content) ON exports TO kilroy_app;
