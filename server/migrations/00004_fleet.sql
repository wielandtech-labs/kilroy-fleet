-- SPDX-License-Identifier: AGPL-3.0-or-later

-- +goose Up

-- Names are unique because CSV files refer to sites and vehicle types by name.
CREATE TABLE sites (
  id uuid PRIMARY KEY,
  org_id uuid NOT NULL REFERENCES orgs (id),
  name text NOT NULL CHECK (name <> ''),
  time_zone text NOT NULL CHECK (time_zone <> ''),
  created_at timestamptz NOT NULL,
  UNIQUE (org_id, id)
);

CREATE UNIQUE INDEX sites_name_key ON sites (org_id, lower(name));

CREATE TABLE vehicle_types (
  id uuid PRIMARY KEY,
  org_id uuid NOT NULL REFERENCES orgs (id),
  name text NOT NULL CHECK (name <> ''),
  inspection_types text[] NOT NULL CHECK (
    cardinality(inspection_types) > 0 AND inspection_types <@ ARRAY['pre_trip', 'post_trip', 'pre_shift']
  ),
  rule_set text NOT NULL CHECK (rule_set IN ('fmcsa_396', 'none')),
  created_at timestamptz NOT NULL,
  UNIQUE (org_id, id)
);

CREATE UNIQUE INDEX vehicle_types_name_key ON vehicle_types (org_id, lower(name));

CREATE TABLE vehicles (
  id uuid PRIMARY KEY,
  org_id uuid NOT NULL REFERENCES orgs (id),
  unit_number text NOT NULL CHECK (unit_number <> ''),
  type_id uuid NOT NULL,
  site_id uuid NOT NULL,
  vin text CHECK (vin <> ''),
  serial_number text CHECK (serial_number <> ''),
  plate text CHECK (plate <> ''),
  meter_unit text NOT NULL CHECK (meter_unit IN ('mi', 'km', 'h')),
  -- Not the calculated vehicle_status in docs/CONTRACTS.md.
  status text NOT NULL CHECK (status IN ('active', 'retired')),
  created_at timestamptz NOT NULL,
  UNIQUE (org_id, id),
  CHECK (vin IS NOT NULL OR serial_number IS NOT NULL),
  CONSTRAINT vehicles_type_fkey FOREIGN KEY (org_id, type_id) REFERENCES vehicle_types (org_id, id),
  CONSTRAINT vehicles_site_fkey FOREIGN KEY (org_id, site_id) REFERENCES sites (org_id, id)
);

-- A retired vehicle's unit number can be given to another one.
CREATE UNIQUE INDEX vehicles_unit_number_key ON vehicles (org_id, lower(unit_number)) WHERE status = 'active';

GRANT SELECT, INSERT, UPDATE ON sites, vehicle_types, vehicles TO kilroy_app;

-- Inspections will name these records, so the server cannot delete them. The role was
-- never granted this; revoking it also undoes any default privileges that the database's
-- owner set up.
REVOKE DELETE, TRUNCATE ON sites, vehicle_types, vehicles FROM kilroy_app, PUBLIC;
