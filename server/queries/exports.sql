-- SPDX-License-Identifier: AGPL-3.0-or-later

-- name: InsertExport :exec
INSERT INTO exports (id, org_id, vehicle_id, format, from_day, to_day, requested_by, requested_at)
VALUES (@id, @org_id, @vehicle_id, @format, @from_day, @to_day, @requested_by, @requested_at);

-- name: GetExport :one
-- Without its file.
SELECT id, vehicle_id, format, from_day, to_day, requested_by, requested_at, status, inspections, expires_at FROM exports
WHERE org_id = @org_id AND id = @id;

-- name: GetExportFile :one
SELECT content, file_name FROM exports WHERE org_id = @org_id AND id = @id AND content IS NOT NULL;

-- name: ListExports :many
-- The latest first. After the first page, before_id is the last export on the previous page.
SELECT id, vehicle_id, format, from_day, to_day, requested_by, requested_at, status, inspections, expires_at FROM exports
WHERE org_id = @org_id AND (expires_at IS NULL OR expires_at > @now)
  AND (sqlc.narg('vehicle_id')::uuid IS NULL OR vehicle_id = sqlc.narg('vehicle_id'))
  AND (sqlc.narg('before_id')::uuid IS NULL OR id < sqlc.narg('before_id'))
ORDER BY id DESC
LIMIT @max_rows;

-- name: FinishExport :exec
UPDATE exports SET status = 'ready', content = @content, file_name = @file_name, inspections = @inspections, expires_at = @expires_at
WHERE org_id = @org_id AND id = @id AND status = 'pending';

-- name: FailExport :exec
UPDATE exports SET status = 'failed', expires_at = @expires_at
WHERE org_id = @org_id AND id = @id AND status = 'pending';

-- name: FailLostExports :exec
-- For exports whose job is gone, which only a crash during its last try can cause.
UPDATE exports SET status = 'failed', expires_at = @expires_at
WHERE status = 'pending' AND requested_at < @before;

-- name: RemoveExpiredFiles :execrows
UPDATE exports SET content = NULL WHERE expires_at <= @now AND content IS NOT NULL;

-- name: DeleteOldExports :exec
DELETE FROM exports WHERE expires_at < @before;

-- name: OrgName :one
SELECT name FROM orgs WHERE id = $1;

-- name: ListUserNames :many
SELECT id, name FROM users WHERE org_id = @org_id;

-- name: ListFleetNames :many
-- The names of sites and vehicle types, and the time zones of sites.
SELECT id, name, time_zone FROM sites WHERE sites.org_id = @org_id
UNION ALL
SELECT id, name, '' FROM vehicle_types WHERE vehicle_types.org_id = @org_id;

-- name: ListFormerValues :many
-- What a vehicle, and every user, site and vehicle type, was before each change, in the order of
-- the changes. Some entries are about something else than the record itself, such as its schedule.
SELECT target_id, at, before FROM audit_entries
WHERE org_id = @org_id AND before IS NOT NULL
  AND (target_kind IN ('user', 'site', 'vehicle_type') OR target_kind = 'vehicle' AND target_id = @vehicle_id)
ORDER BY at, id;
