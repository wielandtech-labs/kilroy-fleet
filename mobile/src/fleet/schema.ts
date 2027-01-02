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
  `
  -- One trip around a vehicle and its trailers. Each vehicle has its own inspection in it.
  CREATE TABLE walkarounds (
    id TEXT PRIMARY KEY,
    user_id TEXT NOT NULL,
    inspection_type TEXT NOT NULL
  );
  ALTER TABLE inspections ADD COLUMN walkaround_id TEXT REFERENCES walkarounds (id);
  CREATE INDEX inspections_walkaround ON inspections (walkaround_id);

  -- The scan that a driver started with, until they choose what to inspect.
  CREATE TABLE starting_scans (
    id TEXT PRIMARY KEY,
    user_id TEXT NOT NULL,
    vehicle_id TEXT NOT NULL,
    zone_id TEXT NOT NULL,
    method TEXT NOT NULL,
    raw TEXT NOT NULL,
    phone_time TEXT NOT NULL
  );
  -- Every scan, and every zone that could not be scanned, with the method 'none' and a reason.
  CREATE TABLE zone_scans (
    id TEXT PRIMARY KEY,
    inspection_id TEXT NOT NULL REFERENCES inspections (id) ON DELETE CASCADE,
    zone_id TEXT NOT NULL,
    method TEXT NOT NULL,
    raw TEXT,
    reason TEXT,
    phone_time TEXT NOT NULL,
    -- Whether the phone knew the tag. Otherwise only the server can tell where it belongs.
    tag_known INTEGER NOT NULL,
    CHECK ((method = 'none') = (raw IS NULL) AND (method = 'none') = (reason IS NOT NULL))
  );
  CREATE INDEX zone_scans_inspection ON zone_scans (inspection_id);
  -- The defect ID, note and photos stay when the driver changes the answer, in case they change it
  -- back. They only count while the result is 'defect'.
  CREATE TABLE answers (
    id TEXT PRIMARY KEY,
    inspection_id TEXT NOT NULL REFERENCES inspections (id) ON DELETE CASCADE,
    component_id TEXT NOT NULL,
    result TEXT NOT NULL,
    defect_id TEXT NOT NULL,
    note TEXT NOT NULL DEFAULT '',
    UNIQUE (inspection_id, component_id)
  );
  -- The files are in the photos folder.
  CREATE TABLE photos (
    id TEXT PRIMARY KEY,
    sha256 TEXT NOT NULL,
    scan_id TEXT REFERENCES zone_scans (id) ON DELETE CASCADE,
    answer_id TEXT REFERENCES answers (id) ON DELETE CASCADE,
    CHECK ((scan_id IS NULL) <> (answer_id IS NULL))
  );
  CREATE INDEX photos_scan ON photos (scan_id);
  CREATE INDEX photos_answer ON photos (answer_id);

  -- The screens that each driver had open, as JSON.
  CREATE TABLE places (
    user_id TEXT PRIMARY KEY,
    screens TEXT NOT NULL
  );
  `,
  `
  -- Signed inspections, of every driver who used this phone. Signing moves an inspection here from
  -- the tables above, so that nothing can change it any more. It is not sent while \`sent_at\` is
  -- NULL, and nothing may delete it then.
  CREATE TABLE submissions (
    id TEXT PRIMARY KEY,
    user_id TEXT NOT NULL,
    walkaround_id TEXT NOT NULL,
    inspection_type TEXT NOT NULL,
    unit_number TEXT NOT NULL,
    signed_at TEXT NOT NULL,
    -- What the driver signed, as JSON in the form of the API. Every attempt sends exactly this.
    record TEXT NOT NULL,
    sent_at TEXT,
    -- Why the server refused it for good, as JSON. It is only sent again when the driver asks.
    refusal TEXT
  );
  CREATE INDEX submissions_user ON submissions (user_id);
  -- The photos that these records name, until the server has both and the file is deleted.
  CREATE TABLE submission_photos (
    id TEXT PRIMARY KEY,
    submission_id TEXT NOT NULL REFERENCES submissions (id),
    sha256 TEXT NOT NULL,
    sent_at TEXT,
    refusal TEXT
  );
  CREATE INDEX submission_photos_submission ON submission_photos (submission_id);
  `,
  `
  -- Signed reviews of a vehicle's last report wait here too. They are never part of an inspection.
  ALTER TABLE submissions ADD COLUMN kind TEXT NOT NULL DEFAULT 'inspection' CHECK (kind IN ('inspection', 'review'));
  -- The defects that a signed inspection reported, as JSON. Until the fleet data from the server is
  -- sure to have the inspection, it can be the last report of its vehicle.
  ALTER TABLE submissions ADD COLUMN report TEXT;
  ALTER TABLE submissions ADD COLUMN in_fleet_data INTEGER NOT NULL DEFAULT 0;
  -- The defect that the driver says is still there. Like the note, it only counts for a defect.
  ALTER TABLE answers ADD COLUMN existing_defect_id TEXT;
  ALTER TABLE reported_defects ADD COLUMN component_id TEXT;
  -- Vehicles now have their last report.
  UPDATE sync_state SET cursor = NULL;
  `,
  `
  -- Vehicle types now say whether they can tow or be towed. Until the next sync, their names decide,
  -- as they did before. The added space lets "bus" also match at the end of a name.
  UPDATE vehicle_types SET record = json_set(record,
    '$.can_tow', json(CASE WHEN name LIKE '%trailer%' OR is_bus THEN 'false' ELSE 'true' END),
    '$.can_be_towed', json(CASE WHEN name LIKE '%trailer%' OR NOT (name LIKE '%tractor%' OR name LIKE '%truck%' OR is_bus) THEN 'true' ELSE 'false' END))
  FROM (SELECT id AS type_id, record->>'name' AS name, lower(record->>'name') || ' ' GLOB '*bus[^a-z0-9_]*' AS is_bus FROM vehicle_types) AS named
  WHERE type_id = id;
  UPDATE sync_state SET cursor = NULL;
  `,
  `
  -- Why the driver took no photo of a defect. It only counts for a defect without one.
  ALTER TABLE answers ADD COLUMN no_photo_reason TEXT;
  `,
  `
  -- The ID with which this phone tells the server what it holds. It is gone together with the work
  -- here, so that a phone that lost its data counts as another one.
  CREATE TABLE this_phone (
    id TEXT NOT NULL,
    one INTEGER PRIMARY KEY DEFAULT 1 CHECK (one = 1)
  );
  `,
]
