-- SPDX-License-Identifier: AGPL-3.0-or-later

-- name: ListSites :many
SELECT id, name, time_zone, status FROM sites
WHERE org_id = @org_id AND id > @after_id
ORDER BY id
LIMIT @max_rows;

-- name: GetSite :one
SELECT id, name, time_zone, status FROM sites WHERE org_id = $1 AND id = $2;

-- name: InsertSite :exec
INSERT INTO sites (id, org_id, name, time_zone, created_at) VALUES ($1, $2, $3, $4, $5);

-- name: UpdateSite :exec
UPDATE sites SET name = @name, time_zone = @time_zone, status = @status WHERE org_id = @org_id AND id = @id;

-- name: CountActiveVehiclesAtSite :one
SELECT count(*) FROM vehicles WHERE org_id = @org_id AND site_id = @site_id AND status = 'active';

-- name: ListVehicleTypes :many
SELECT id, name, inspection_types, rule_set, can_tow, can_be_towed FROM vehicle_types
WHERE org_id = @org_id AND id > @after_id
ORDER BY id
LIMIT @max_rows;

-- name: GetVehicleType :one
SELECT id, name, inspection_types, rule_set, can_tow, can_be_towed FROM vehicle_types WHERE org_id = $1 AND id = $2;

-- name: GetVehicleTypeByName :one
SELECT id, name, inspection_types, rule_set, can_tow, can_be_towed FROM vehicle_types WHERE org_id = @org_id AND lower(name) = lower(@name);

-- name: InsertVehicleType :exec
INSERT INTO vehicle_types (id, org_id, name, inspection_types, rule_set, can_tow, can_be_towed, created_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8);

-- name: UpdateVehicleType :exec
UPDATE vehicle_types SET name = @name, inspection_types = @inspection_types, rule_set = @rule_set,
  can_tow = @can_tow, can_be_towed = @can_be_towed
WHERE org_id = @org_id AND id = @id;

-- name: ListVehicles :many
SELECT v.id, v.unit_number, v.type_id, v.site_id, coalesce(v.vin, '')::text AS vin,
  coalesce(v.serial_number, '')::text AS serial_number, coalesce(v.plate, '')::text AS plate, v.meter_unit, v.status,
  vehicle_status(v.org_id, v.id)::text AS vehicle_status, h.id AS hold_id, h.reason, h.placed_by, h.placed_at
FROM vehicles v LEFT JOIN vehicle_holds h ON h.org_id = v.org_id AND h.vehicle_id = v.id AND h.released_at IS NULL
WHERE v.org_id = @org_id AND v.id > @after_id
ORDER BY v.id
LIMIT @max_rows;

-- name: GetVehicle :one
SELECT v.id, v.unit_number, v.type_id, v.site_id, coalesce(v.vin, '')::text AS vin,
  coalesce(v.serial_number, '')::text AS serial_number, coalesce(v.plate, '')::text AS plate, v.meter_unit, v.status,
  vehicle_status(v.org_id, v.id)::text AS vehicle_status, h.id AS hold_id, h.reason, h.placed_by, h.placed_at
FROM vehicles v LEFT JOIN vehicle_holds h ON h.org_id = v.org_id AND h.vehicle_id = v.id AND h.released_at IS NULL
WHERE v.org_id = @org_id AND v.id = @id;

-- name: InsertVehicle :exec
INSERT INTO vehicles (id, org_id, unit_number, type_id, site_id, vin, serial_number, plate, meter_unit, status, created_at)
VALUES (@id, @org_id, @unit_number, @type_id, @site_id, nullif(@vin::text, ''), nullif(@serial_number::text, ''),
  nullif(@plate::text, ''), @meter_unit, @status, @created_at);

-- name: UpdateVehicle :exec
UPDATE vehicles SET unit_number = @unit_number, type_id = @type_id, site_id = @site_id, vin = nullif(@vin::text, ''),
  serial_number = nullif(@serial_number::text, ''), plate = nullif(@plate::text, ''), meter_unit = @meter_unit, status = @status
WHERE org_id = @org_id AND id = @id;

-- name: ListVehicleHolds :many
-- The latest first. After the first page, before_id is the last hold on the previous page.
SELECT id, vehicle_id, reason, placed_by, placed_at, released_by, released_at, release_reason FROM vehicle_holds
WHERE org_id = @org_id AND vehicle_id = @vehicle_id AND (sqlc.narg('before_id')::uuid IS NULL OR id < sqlc.narg('before_id'))
ORDER BY id DESC
LIMIT @max_rows;

-- name: GetVehicleHold :one
SELECT id, vehicle_id, reason, placed_by, placed_at, released_by, released_at, release_reason FROM vehicle_holds
WHERE org_id = @org_id AND vehicle_id = @vehicle_id AND id = @id;

-- name: InsertVehicleHold :exec
INSERT INTO vehicle_holds (id, org_id, vehicle_id, reason, placed_by, placed_at)
VALUES (@id, @org_id, @vehicle_id, @reason, @placed_by, @placed_at);

-- name: ReleaseVehicleHold :exec
UPDATE vehicle_holds SET released_by = @released_by, released_at = @released_at, release_reason = @release_reason
WHERE org_id = @org_id AND id = @id;
