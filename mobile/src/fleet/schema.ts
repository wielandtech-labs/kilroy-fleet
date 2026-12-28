// SPDX-License-Identifier: Apache-2.0

/**
 * Each step brings the database from one version to the next. Only add steps at the end: phones
 * have already run the earlier ones. After a step that keeps something new from the server, the
 * phone needs everything again, so end it with `UPDATE sync_state SET cursor = NULL`.
 *
 * `record` is the whole record as JSON, in the form of the API.
 */
export const migrations = [
  `
  CREATE TABLE sites (
    id TEXT PRIMARY KEY,
    record TEXT NOT NULL
  );
  CREATE TABLE vehicle_types (
    id TEXT PRIMARY KEY,
    record TEXT NOT NULL
  );
  -- A removed vehicle or template version is only here for an inspection that still needs it.
  -- Do not offer it for a new one.
  CREATE TABLE vehicles (
    id TEXT PRIMARY KEY,
    unit_number TEXT NOT NULL,
    record TEXT NOT NULL,
    removed INTEGER NOT NULL DEFAULT 0
  );
  CREATE TABLE template_versions (
    id TEXT PRIMARY KEY,
    vehicle_type_id TEXT NOT NULL,
    inspection_type TEXT NOT NULL,
    record TEXT NOT NULL,
    removed INTEGER NOT NULL DEFAULT 0
  );
  -- The vehicle of a tag may be missing, because a retired vehicle can still have tags.
  CREATE TABLE tags (
    id TEXT PRIMARY KEY,
    public_id_sha256 TEXT NOT NULL,
    vehicle_id TEXT NOT NULL,
    zone_id TEXT NOT NULL
  );
  CREATE INDEX tags_public_id ON tags (public_id_sha256);

  -- One row, once a sync has finished. Without a cursor, the next one gets everything.
  CREATE TABLE sync_state (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    cursor TEXT,
    synced_at TEXT NOT NULL
  );

  -- Inspections that the server does not have yet, of every driver who used this phone.
  CREATE TABLE inspections (
    id TEXT PRIMARY KEY,
    user_id TEXT NOT NULL,
    vehicle_id TEXT NOT NULL REFERENCES vehicles (id),
    template_version_id TEXT NOT NULL REFERENCES template_versions (id)
  );
  CREATE INDEX inspections_vehicle ON inspections (vehicle_id);
  CREATE INDEX inspections_template_version ON inspections (template_version_id);
  `,
  `
  -- Defects that drivers reported on this phone, until the fleet data from the server is sure to
  -- have them. Leave out a problem that the driver only confirmed, because it is there already.
  CREATE TABLE reported_defects (
    id TEXT PRIMARY KEY,
    vehicle_id TEXT NOT NULL,
    zone_name TEXT NOT NULL,
    component_name TEXT NOT NULL,
    severity TEXT NOT NULL CHECK (severity IN ('safety', 'minor')),
    note TEXT NOT NULL,
    sent INTEGER NOT NULL DEFAULT 0
  );
  CREATE INDEX reported_defects_vehicle ON reported_defects (vehicle_id);
  -- Vehicles now have a status and their open defects. Until the next sync, nobody knows them.
  UPDATE vehicles SET record = json_set(record,
    '$.vehicle_status', NULL, '$.hold', NULL, '$.pending_defects', json('[]'));
  UPDATE sync_state SET cursor = NULL;
  `,
]
