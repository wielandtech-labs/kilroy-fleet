-- SPDX-License-Identifier: AGPL-3.0-or-later

-- +goose Up

-- Zones and components keep their ID from one template version to the next, and across the
-- inspection types of a vehicle type. Their names and settings can differ between versions,
-- so those are in the versions; these tables only say which IDs exist.
CREATE TABLE zones (
  id uuid PRIMARY KEY,
  org_id uuid NOT NULL,
  type_id uuid NOT NULL,
  UNIQUE (org_id, id),
  FOREIGN KEY (org_id, type_id) REFERENCES vehicle_types (org_id, id)
);

CREATE TABLE components (
  id uuid PRIMARY KEY,
  org_id uuid NOT NULL,
  type_id uuid NOT NULL,
  UNIQUE (org_id, id),
  FOREIGN KEY (org_id, type_id) REFERENCES vehicle_types (org_id, id)
);

CREATE TABLE template_drafts (
  id uuid PRIMARY KEY,
  org_id uuid NOT NULL,
  type_id uuid NOT NULL,
  inspection_type text NOT NULL CHECK (inspection_type IN ('pre_trip', 'post_trip', 'pre_shift')),
  revision integer NOT NULL CHECK (revision > 0),
  content jsonb NOT NULL,
  updated_at timestamptz NOT NULL,
  CONSTRAINT template_drafts_one_key UNIQUE (org_id, type_id, inspection_type),
  FOREIGN KEY (org_id, type_id) REFERENCES vehicle_types (org_id, id)
);

-- A version is one row, zones and components included, so that a role that can only add rows
-- cannot change any part of an existing version.
CREATE TABLE template_versions (
  id uuid PRIMARY KEY,
  org_id uuid NOT NULL,
  type_id uuid NOT NULL,
  inspection_type text NOT NULL CHECK (inspection_type IN ('pre_trip', 'post_trip', 'pre_shift')),
  number integer NOT NULL CHECK (number > 0),
  rule_set text NOT NULL CHECK (rule_set IN ('fmcsa_396', 'none')),
  content jsonb NOT NULL,
  published_at timestamptz NOT NULL,
  UNIQUE (org_id, id),
  UNIQUE (org_id, type_id, inspection_type, number),
  FOREIGN KEY (org_id, type_id) REFERENCES vehicle_types (org_id, id)
);

GRANT SELECT, INSERT, UPDATE, DELETE ON template_drafts TO kilroy_app;
GRANT SELECT, INSERT ON zones, components, template_versions TO kilroy_app;

-- The role was never granted these; revoking them also undoes any default privileges that
-- the database's owner set up.
REVOKE UPDATE, DELETE, TRUNCATE ON zones, components, template_versions FROM kilroy_app, PUBLIC;
