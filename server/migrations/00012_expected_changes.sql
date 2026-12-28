-- SPDX-License-Identifier: AGPL-3.0-or-later

-- +goose Up

-- The matching inspection that was completed first. An excused row can have one too.
ALTER TABLE expected_inspections
  ADD COLUMN inspection_id uuid,
  ADD CONSTRAINT expected_inspections_org_id_id_key UNIQUE (org_id, id),
  ADD FOREIGN KEY (org_id, inspection_id) REFERENCES inspections (org_id, id),
  ADD CONSTRAINT expected_inspections_done_by CHECK (
    status = 'excused' OR (status IN ('done', 'late')) = (inspection_id IS NOT NULL)
  );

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

GRANT UPDATE (status, inspection_id) ON expected_inspections TO kilroy_app;
GRANT SELECT, INSERT ON expected_inspection_changes TO kilroy_app;
REVOKE UPDATE, DELETE, TRUNCATE ON expected_inspection_changes FROM kilroy_app, PUBLIC;
