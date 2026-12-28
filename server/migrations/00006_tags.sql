-- SPDX-License-Identifier: AGPL-3.0-or-later

-- +goose Up

CREATE TABLE tags (
  id uuid PRIMARY KEY,
  org_id uuid NOT NULL REFERENCES orgs (id),
  public_id text NOT NULL UNIQUE CHECK (public_id ~ '^[a-z2-7]{26}$'),
  status text NOT NULL CHECK (status IN ('unassigned', 'active', 'damaged', 'retired')),
  created_at timestamptz NOT NULL,
  retired_at timestamptz,
  retired_reason text CHECK (retired_reason <> ''),
  UNIQUE (org_id, id),
  CHECK ((status = 'retired') = (retired_at IS NOT NULL)),
  CHECK ((status = 'retired') = (retired_reason IS NOT NULL))
);

-- Where each tag has been. An assignment holds from started_at up to, but not including,
-- ended_at, so at the moment of a change only the new one holds.
CREATE TABLE tag_assignments (
  id uuid PRIMARY KEY,
  org_id uuid NOT NULL,
  tag_id uuid NOT NULL,
  vehicle_id uuid NOT NULL,
  zone_id uuid NOT NULL,
  started_at timestamptz NOT NULL,
  ended_at timestamptz CHECK (ended_at >= started_at),
  FOREIGN KEY (org_id, tag_id) REFERENCES tags (org_id, id),
  CONSTRAINT tag_assignments_vehicle_fkey FOREIGN KEY (org_id, vehicle_id) REFERENCES vehicles (org_id, id),
  FOREIGN KEY (org_id, zone_id) REFERENCES zones (org_id, id)
);

CREATE UNIQUE INDEX tag_assignments_one_tag_per_zone ON tag_assignments (org_id, vehicle_id, zone_id) WHERE ended_at IS NULL;
CREATE UNIQUE INDEX tag_assignments_one_zone_per_tag ON tag_assignments (org_id, tag_id) WHERE ended_at IS NULL;
CREATE INDEX tag_assignments_zone_history ON tag_assignments (org_id, vehicle_id, zone_id, started_at);
CREATE INDEX tag_assignments_tag_history ON tag_assignments (org_id, tag_id, started_at);

GRANT SELECT, INSERT ON tags, tag_assignments TO kilroy_app;
GRANT UPDATE (status, retired_at, retired_reason) ON tags TO kilroy_app;
GRANT UPDATE (ended_at) ON tag_assignments TO kilroy_app;

-- Scans are judged by this history, so the server cannot delete or rewrite it. The role was
-- never granted this; revoking it also undoes any default privileges that the database's
-- owner set up.
REVOKE DELETE, TRUNCATE ON tags, tag_assignments FROM kilroy_app, PUBLIC;
