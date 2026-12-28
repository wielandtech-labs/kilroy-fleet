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
SELECT id, name, inspection_types, rule_set FROM vehicle_types
WHERE org_id = @org_id AND id > @after_id
ORDER BY id
LIMIT @max_rows;

-- name: GetVehicleType :one
SELECT id, name, inspection_types, rule_set FROM vehicle_types WHERE org_id = $1 AND id = $2;

-- name: GetVehicleTypeByName :one
SELECT id, name, inspection_types, rule_set FROM vehicle_types WHERE org_id = @org_id AND lower(name) = lower(@name);

-- name: InsertVehicleType :exec
INSERT INTO vehicle_types (id, org_id, name, inspection_types, rule_set, created_at) VALUES ($1, $2, $3, $4, $5, $6);

-- name: UpdateVehicleType :exec
UPDATE vehicle_types SET name = @name, inspection_types = @inspection_types, rule_set = @rule_set
WHERE org_id = @org_id AND id = @id;

-- name: ListVehicles :many
SELECT id, unit_number, type_id, site_id, coalesce(vin, '')::text AS vin,
  coalesce(serial_number, '')::text AS serial_number, coalesce(plate, '')::text AS plate, meter_unit, status
FROM vehicles
WHERE org_id = @org_id AND id > @after_id
ORDER BY id
LIMIT @max_rows;

-- name: GetVehicle :one
SELECT id, unit_number, type_id, site_id, coalesce(vin, '')::text AS vin,
  coalesce(serial_number, '')::text AS serial_number, coalesce(plate, '')::text AS plate, meter_unit, status
FROM vehicles
WHERE org_id = @org_id AND id = @id;

-- name: InsertVehicle :exec
INSERT INTO vehicles (id, org_id, unit_number, type_id, site_id, vin, serial_number, plate, meter_unit, status, created_at)
VALUES (@id, @org_id, @unit_number, @type_id, @site_id, nullif(@vin::text, ''), nullif(@serial_number::text, ''),
  nullif(@plate::text, ''), @meter_unit, @status, @created_at);

-- name: UpdateVehicle :exec
UPDATE vehicles SET unit_number = @unit_number, type_id = @type_id, site_id = @site_id, vin = nullif(@vin::text, ''),
  serial_number = nullif(@serial_number::text, ''), plate = nullif(@plate::text, ''), meter_unit = @meter_unit, status = @status
WHERE org_id = @org_id AND id = @id;
