-- SPDX-License-Identifier: AGPL-3.0-or-later

-- +goose Up

-- A tag that drivers reported as missing or unreadable, until someone deals with it. This is
-- about the tag only: nothing here is part of the vehicle's status.
CREATE TABLE tag_repair_tasks (
  id uuid NOT NULL,
  org_id uuid NOT NULL,
  vehicle_id uuid NOT NULL,
  zone_id uuid NOT NULL,
  closed_at timestamptz,
  closed_by uuid,
  -- A task is closed by a tag that was put in the zone, or by hand with a reason.
  new_tag_id uuid,
  closed_reason text CHECK (closed_reason <> ''),
  PRIMARY KEY (org_id, id),
  CHECK ((closed_at IS NULL) = (closed_by IS NULL)),
  CHECK (num_nonnulls(new_tag_id, closed_reason) = CASE WHEN closed_at IS NULL THEN 0 ELSE 1 END),
  FOREIGN KEY (org_id, vehicle_id) REFERENCES vehicles (org_id, id),
  FOREIGN KEY (org_id, zone_id) REFERENCES zones (org_id, id),
  FOREIGN KEY (org_id, closed_by) REFERENCES users (org_id, id),
  FOREIGN KEY (org_id, new_tag_id) REFERENCES tags (org_id, id)
);

CREATE UNIQUE INDEX tag_repair_tasks_one_open_per_zone ON tag_repair_tasks (org_id, vehicle_id, zone_id) WHERE closed_at IS NULL;
CREATE INDEX tag_repair_tasks_zone_history ON tag_repair_tasks (org_id, vehicle_id, zone_id, closed_at);

-- The scans in which drivers reported the problem.
CREATE TABLE tag_reports (
  org_id uuid NOT NULL,
  scan_id uuid NOT NULL,
  task_id uuid NOT NULL,
  reported_at timestamptz NOT NULL, -- corrected for the phone's clock
  PRIMARY KEY (org_id, scan_id),
  FOREIGN KEY (org_id, scan_id) REFERENCES zone_scans (org_id, id),
  FOREIGN KEY (org_id, task_id) REFERENCES tag_repair_tasks (org_id, id)
);

CREATE INDEX tag_reports_by_task ON tag_reports (org_id, task_id, reported_at);

GRANT SELECT, INSERT ON tag_repair_tasks, tag_reports TO kilroy_app;
GRANT UPDATE (closed_at, closed_by, new_tag_id, closed_reason) ON tag_repair_tasks TO kilroy_app;
