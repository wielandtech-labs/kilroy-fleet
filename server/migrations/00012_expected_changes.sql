-- SPDX-License-Identifier: AGPL-3.0-or-later

-- +goose Up

-- The matching inspection that was completed first. An excused row can have one too.
ALTER TABLE expected_inspections
  ADD COLUMN inspection_id uuid,
  ADD CONSTRAINT expected_inspections_org_id_id_key UNIQUE (org_id, id),
  ADD FOREIGN KEY (org_id, inspection_id) REFERENCES inspections (org_id, id);

CREATE INDEX expected_inspections_due ON expected_inspections (org_id, grace_ends_at) WHERE status = 'due';

-- Why a row has its status. The number counts from 1 for each row.
CREATE TABLE expected_inspection_changes (
  org_id uuid NOT NULL,
  expected_inspection_id uuid NOT NULL,
  number integer NOT NULL CHECK (number > 0),
  from_status text NOT NULL CHECK (from_status IN ('due', 'done', 'late', 'missed', 'excused')),
  to_status text NOT NULL CHECK (to_status IN ('due', 'done', 'late', 'missed', 'excused')),
  cause text NOT NULL CHECK (cause IN ('inspection', 'grace_ended', 'excused', 'excuse_undone')),
  inspection_id uuid,
  actor_id uuid,
  reason text CHECK (reason <> ''),
  changed_at timestamptz NOT NULL,
  PRIMARY KEY (org_id, expected_inspection_id, number),
  CHECK (from_status <> to_status),
  CHECK ((cause = 'inspection') = (inspection_id IS NOT NULL)),
  CHECK ((cause IN ('excused', 'excuse_undone')) = (actor_id IS NOT NULL)),
  CHECK ((cause = 'excused') = (reason IS NOT NULL)),
  -- The server only deletes rows of days ahead. One of those has a history if someone excused
  -- it and undid that, which the audit log keeps.
  FOREIGN KEY (org_id, expected_inspection_id) REFERENCES expected_inspections (org_id, id) ON DELETE CASCADE,
  FOREIGN KEY (org_id, inspection_id) REFERENCES inspections (org_id, id),
  FOREIGN KEY (org_id, actor_id) REFERENCES users (org_id, id)
);

-- Inspections that arrived before this migration. From now on, the server matches each one as
-- it arrives.
WITH first AS (
  SELECT DISTINCT ON (e.id) e.org_id, e.id, i.id AS inspection_id,
    CASE WHEN i.completed_at <= e.deadline_at THEN 'done' ELSE 'late' END AS status
  FROM expected_inspections e
    JOIN inspections i ON i.org_id = e.org_id AND i.vehicle_id = e.vehicle_id
      AND (i.completed_at AT TIME ZONE e.time_zone)::date = e.day
    JOIN template_versions t ON t.org_id = i.org_id AND t.id = i.template_version_id AND t.inspection_type = e.inspection_type
  WHERE e.status = 'due'
  ORDER BY e.id, i.completed_at, i.id
), matched AS (
  UPDATE expected_inspections e SET status = f.status, inspection_id = f.inspection_id
  FROM first f WHERE e.org_id = f.org_id AND e.id = f.id
  RETURNING e.org_id, e.id, e.status, e.inspection_id
)
INSERT INTO expected_inspection_changes (org_id, expected_inspection_id, number, from_status, to_status, cause, inspection_id, changed_at)
SELECT org_id, id, 1, 'due', status, 'inspection', inspection_id, now() FROM matched;

-- Postgres cannot change a table whose foreign keys still have to be checked.
SET CONSTRAINTS ALL IMMEDIATE;

ALTER TABLE expected_inspections ADD CONSTRAINT expected_inspections_done_by CHECK (
  status = 'excused' OR (status IN ('done', 'late')) = (inspection_id IS NOT NULL)
);

GRANT UPDATE (status, inspection_id) ON expected_inspections TO kilroy_app;
GRANT SELECT, INSERT ON expected_inspection_changes TO kilroy_app;
REVOKE UPDATE, DELETE, TRUNCATE ON expected_inspection_changes FROM kilroy_app, PUBLIC;
