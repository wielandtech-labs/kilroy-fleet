-- SPDX-License-Identifier: AGPL-3.0-or-later

-- name: GetSyncPosition :one
-- The revision is zero if nothing has changed yet.
SELECT sync_epoch, (SELECT coalesce(max(revision), 0) FROM sync_changes WHERE org_id = orgs.id)::bigint AS revision
FROM orgs WHERE id = $1;

-- name: ListSyncChanges :many
SELECT kind, record_id, revision FROM sync_changes
WHERE org_id = @org_id AND revision > @after
ORDER BY revision
LIMIT @max_rows;

-- name: SyncSites :many
-- Includes retired sites, because a phone can still have an unsent inspection of a vehicle there.
SELECT id, name, time_zone, status FROM sites WHERE org_id = @org_id AND id = ANY(@ids::uuid[]) ORDER BY id;

-- name: SyncVehicleTypes :many
SELECT id, name, inspection_types, rule_set, can_tow, can_be_towed FROM vehicle_types
WHERE org_id = @org_id AND id = ANY(@ids::uuid[])
ORDER BY id;

-- name: SyncVehicles :many
-- Leaves out retired vehicles.
SELECT v.id, v.unit_number, v.type_id, v.site_id, coalesce(v.vin, '')::text AS vin,
  coalesce(v.serial_number, '')::text AS serial_number, coalesce(v.plate, '')::text AS plate, v.meter_unit, v.status,
  vehicle_status(v.org_id, v.id)::text AS vehicle_status, h.id AS hold_id, h.reason, h.placed_by, h.placed_at
FROM vehicles v LEFT JOIN vehicle_holds h ON h.org_id = v.org_id AND h.vehicle_id = v.id AND h.released_at IS NULL
WHERE v.org_id = @org_id AND v.id = ANY(@ids::uuid[]) AND v.status = 'active'
ORDER BY v.id;

-- name: SyncPendingDefects :many
-- The defects that still have to be dealt with, in the order of the mechanics' queue.
SELECT d.id, d.vehicle_id, d.component_id, d.zone_name, d.component_name, d.status, d.severity, d.reported_at, e.text AS note
FROM defects d JOIN defect_events e ON e.org_id = d.org_id AND e.defect_id = d.id AND e.number = 1
WHERE d.org_id = @org_id AND d.vehicle_id = ANY(@vehicle_ids::uuid[]) AND d.status IN ('open', 'in_progress', 'waiting_parts')
ORDER BY d.severity <> 'safety', d.reported_at, d.id;

-- name: SyncTemplateVersions :many
-- Leaves out versions that have a newer one.
SELECT v.id, v.type_id, v.inspection_type, v.number, v.rule_set, v.published_at, v.content FROM template_versions v
WHERE v.org_id = @org_id AND v.id = ANY(@ids::uuid[]) AND NOT EXISTS (
  SELECT 1 FROM template_versions newer
  WHERE newer.org_id = v.org_id AND newer.type_id = v.type_id AND newer.inspection_type = v.inspection_type
    AND newer.number > v.number)
ORDER BY v.id;
