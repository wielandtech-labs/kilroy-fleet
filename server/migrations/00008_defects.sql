-- SPDX-License-Identifier: AGPL-3.0-or-later

-- +goose Up

-- The defect that the driver says a problem was already reported as. A phone can name one
-- that is gone or on another vehicle, and the record keeps what it said, so there is no
-- foreign key.
ALTER TABLE answers ADD COLUMN existing_defect_id uuid,
  ADD CHECK (existing_defect_id IS NULL OR result = 'defect'),
  ADD COLUMN tracked_defect_id uuid;

-- The phone creates the ID if a driver reported the defect, so it is unique only within an
-- org. What the report said is in event 1. The last four columns repeat what replaying the
-- events gives, so that lists can filter on them.
CREATE TABLE defects (
  id uuid NOT NULL,
  org_id uuid NOT NULL,
  vehicle_id uuid NOT NULL,
  component_id uuid,
  -- As they were when the defect was reported.
  zone_name text,
  component_name text,
  reported_at timestamptz NOT NULL,
  status text NOT NULL CHECK (status IN ('open', 'in_progress', 'waiting_parts', 'resolved', 'closed')),
  severity text NOT NULL CHECK (severity IN ('safety', 'minor')),
  assignee_id uuid,
  revision integer NOT NULL CHECK (revision > 0), -- the number of the latest event
  PRIMARY KEY (org_id, id),
  CHECK ((component_id IS NULL) = (zone_name IS NULL)),
  CHECK ((component_id IS NULL) = (component_name IS NULL)),
  FOREIGN KEY (org_id, vehicle_id) REFERENCES vehicles (org_id, id),
  FOREIGN KEY (org_id, component_id) REFERENCES components (org_id, id),
  FOREIGN KEY (org_id, assignee_id) REFERENCES users (org_id, id)
);

-- Safety defects first, and then the oldest.
CREATE INDEX defects_queue ON defects (org_id, (severity <> 'safety'), reported_at, id);
CREATE INDEX defects_by_vehicle ON defects (org_id, vehicle_id);

CREATE TABLE defect_events (
  org_id uuid NOT NULL,
  defect_id uuid NOT NULL,
  number integer NOT NULL CHECK (number > 0),
  kind text NOT NULL CHECK (kind IN (
    'reported', 'still_present', 'status_changed', 'severity_changed', 'assigned', 'commented', 'work_recorded')),
  actor_id uuid, -- null if the server did it
  at timestamptz NOT NULL,
  status text CHECK (status IN ('open', 'in_progress', 'waiting_parts', 'resolved', 'closed')),
  severity text CHECK (severity IN ('safety', 'minor')),
  assignee_id uuid,
  text text CHECK (text <> ''),
  inspection_id uuid,
  photo_ids uuid[] NOT NULL,
  work jsonb,
  PRIMARY KEY (org_id, defect_id, number),
  CHECK ((kind = 'reported') = (number = 1)),
  CHECK (actor_id IS NOT NULL OR kind = 'status_changed'),
  CHECK ((kind IN ('reported', 'status_changed')) = (status IS NOT NULL)),
  CHECK ((kind IN ('reported', 'severity_changed')) = (severity IS NOT NULL)),
  CHECK (assignee_id IS NULL OR kind = 'assigned'),
  CHECK (text IS NOT NULL OR kind IN ('status_changed', 'severity_changed', 'assigned')),
  CHECK (inspection_id IS NULL OR kind IN ('reported', 'still_present')),
  CHECK (inspection_id IS NOT NULL OR kind <> 'still_present'),
  CHECK ((kind = 'work_recorded') = (work IS NOT NULL)),
  FOREIGN KEY (org_id, defect_id) REFERENCES defects (org_id, id),
  FOREIGN KEY (org_id, actor_id) REFERENCES users (org_id, id),
  FOREIGN KEY (org_id, assignee_id) REFERENCES users (org_id, id),
  FOREIGN KEY (org_id, inspection_id) REFERENCES inspections (org_id, id)
);

-- Defects from inspections that were submitted before this table existed.
INSERT INTO defects (id, org_id, vehicle_id, component_id, zone_name, component_name, reported_at, status, severity, revision)
SELECT a.defect_id, a.org_id, i.vehicle_id, a.component_id, zone->>'name', component->>'name', i.completed_at,
  'open', component->>'default_severity', 1
FROM answers a
  JOIN inspections i ON i.org_id = a.org_id AND i.id = a.inspection_id
  JOIN template_versions v ON v.org_id = i.org_id AND v.id = i.template_version_id
  CROSS JOIN jsonb_array_elements(v.content->'zones') AS zone
  CROSS JOIN jsonb_array_elements(zone->'components') AS component
WHERE a.defect_id IS NOT NULL AND (component->>'id')::uuid = a.component_id;

INSERT INTO defect_events (org_id, defect_id, number, kind, actor_id, at, status, severity, text, inspection_id, photo_ids)
SELECT d.org_id, d.id, 1, 'reported', s.signer_id, i.received_at, d.status, d.severity, a.defect_note, i.id, a.defect_photo_ids
FROM defects d
  JOIN answers a ON a.org_id = d.org_id AND a.defect_id = d.id
  JOIN inspections i ON i.org_id = a.org_id AND i.id = a.inspection_id
  JOIN signatures s ON s.org_id = i.org_id AND s.inspection_id = i.id;

-- The defect that each report became or was added to. An older server that still runs does not
-- fill this in, so it cannot save a report that nothing tracks. The phone sends it again later.
UPDATE answers SET tracked_defect_id = defect_id WHERE defect_id IS NOT NULL;
ALTER TABLE answers ADD CONSTRAINT answers_defect_is_tracked CHECK ((result = 'defect') = (tracked_defect_id IS NOT NULL)),
  ADD FOREIGN KEY (org_id, tracked_defect_id) REFERENCES defects (org_id, id);

-- History is only added to. The role was never granted these; revoking them also undoes any
-- default privileges that the database's owner set up. This comes first, because it would take
-- back the grant of single columns too.
REVOKE UPDATE, DELETE, TRUNCATE ON defects, defect_events FROM kilroy_app, PUBLIC;

GRANT SELECT, INSERT ON defects, defect_events TO kilroy_app;
GRANT UPDATE (status, severity, assignee_id, revision) ON defects TO kilroy_app;
