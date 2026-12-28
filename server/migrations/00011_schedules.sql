-- SPDX-License-Identifier: AGPL-3.0-or-later

-- +goose Up

-- When inspections are expected. The audit log keeps earlier forms of a schedule.
CREATE TABLE schedules (
  id uuid PRIMARY KEY,
  org_id uuid NOT NULL,
  site_id uuid,
  vehicle_id uuid,
  weekdays text[] NOT NULL CHECK (
    weekdays <@ ARRAY['monday', 'tuesday', 'wednesday', 'thursday', 'friday', 'saturday', 'sunday']
  ),
  inspections jsonb NOT NULL, -- a list of ScheduledInspection, as in the API
  CONSTRAINT schedules_one_owner CHECK (num_nonnulls(site_id, vehicle_id) = 1),
  UNIQUE (org_id, site_id),
  UNIQUE (org_id, vehicle_id),
  FOREIGN KEY (org_id, site_id) REFERENCES sites (org_id, id),
  FOREIGN KEY (org_id, vehicle_id) REFERENCES vehicles (org_id, id)
);

CREATE TABLE site_holidays (
  id uuid PRIMARY KEY,
  org_id uuid NOT NULL,
  site_id uuid NOT NULL,
  day date NOT NULL,
  name text NOT NULL CHECK (name <> ''),
  CONSTRAINT site_holidays_day_key UNIQUE (org_id, site_id, day),
  FOREIGN KEY (org_id, site_id) REFERENCES sites (org_id, id)
);

CREATE TABLE unused_days (
  id uuid PRIMARY KEY,
  org_id uuid NOT NULL,
  vehicle_id uuid NOT NULL,
  day date NOT NULL,
  reason text NOT NULL CHECK (reason <> ''),
  CONSTRAINT unused_days_day_key UNIQUE (org_id, vehicle_id, day),
  FOREIGN KEY (org_id, vehicle_id) REFERENCES vehicles (org_id, id)
);

-- The site, time zone and times are those that held when the day began, so that a later
-- change of the vehicle, site or schedule does not reach back.
CREATE TABLE expected_inspections (
  id uuid PRIMARY KEY,
  org_id uuid NOT NULL,
  vehicle_id uuid NOT NULL,
  inspection_type text NOT NULL CHECK (inspection_type IN ('pre_trip', 'post_trip', 'pre_shift')),
  day date NOT NULL,
  site_id uuid NOT NULL,
  time_zone text NOT NULL CHECK (time_zone <> ''),
  deadline_at timestamptz NOT NULL,
  grace_ends_at timestamptz NOT NULL CHECK (grace_ends_at >= deadline_at),
  status text NOT NULL DEFAULT 'due' CHECK (status IN ('due', 'done', 'late', 'missed', 'excused')),
  UNIQUE (org_id, vehicle_id, day, inspection_type),
  FOREIGN KEY (org_id, vehicle_id) REFERENCES vehicles (org_id, id),
  FOREIGN KEY (org_id, site_id) REFERENCES sites (org_id, id)
);

CREATE INDEX expected_inspections_by_day ON expected_inspections (org_id, day);

GRANT SELECT, INSERT, UPDATE, DELETE ON schedules TO kilroy_app;
-- Rows of future days are replaced when a schedule changes. The server never deletes others.
GRANT SELECT, INSERT, DELETE ON site_holidays, unused_days, expected_inspections TO kilroy_app;
REVOKE TRUNCATE ON schedules, site_holidays, unused_days, expected_inspections FROM kilroy_app, PUBLIC;
