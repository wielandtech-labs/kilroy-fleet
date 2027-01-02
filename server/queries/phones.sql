-- SPDX-License-Identifier: AGPL-3.0-or-later

-- name: SavePhone :exec
INSERT INTO phones (id, org_id, name, app_version, platform, reported_by, reported_at)
VALUES ($1, $2, $3, $4, $5, $6, $7)
ON CONFLICT (org_id, id) DO UPDATE SET name = excluded.name, app_version = excluded.app_version, platform = excluded.platform,
  reported_by = excluded.reported_by, reported_at = excluded.reported_at;

-- name: DeletePhoneUnsent :exec
DELETE FROM phone_unsent WHERE org_id = @org_id AND phone_id = @phone_id;

-- name: InsertPhoneUnsent :batchexec
-- Adds nothing if the driver is not in the org. A phone can hold the work of someone in another org
-- on the same server.
INSERT INTO phone_unsent (org_id, phone_id, report_id, kind, driver_id, unit_number, signed_at, photo_ids, refusal)
SELECT u.org_id, @phone_id::uuid, @report_id::uuid, @kind::text, u.id, @unit_number::text, @signed_at::timestamptz, @photo_ids::uuid[], sqlc.narg('refusal')::text
FROM users u WHERE u.org_id = @org_id AND u.id = @driver_id
ON CONFLICT DO NOTHING;

-- name: ListAppPhones :many
SELECT id, name, app_version, platform, reported_by, reported_at FROM phones
WHERE org_id = @org_id AND id > @after_id
ORDER BY id
LIMIT @max_rows;

-- name: ListHeldReports :many
SELECT phone_id, report_id, kind, driver_id, unit_number, signed_at, refusal FROM held_reports
WHERE org_id = @org_id AND phone_id = ANY(@phone_ids::uuid[])
ORDER BY phone_id, signed_at, report_id;

-- name: CountPhonesNeedingAttention :one
SELECT count(DISTINCT phone_id) FROM held_reports
WHERE org_id = @org_id AND (refusal IS NOT NULL OR signed_at < @signed_before::timestamptz);

-- name: LockAppPhone :one
SELECT name FROM phones WHERE org_id = $1 AND id = $2 FOR UPDATE;

-- name: DeleteAppPhone :exec
DELETE FROM phones WHERE org_id = $1 AND id = $2;

-- name: DeleteSilentPhones :execrows
-- In every org. A phone that held something stays, because that may be lost.
DELETE FROM phones p WHERE p.reported_at < @before
  AND NOT EXISTS (SELECT FROM held_reports h WHERE h.org_id = p.org_id AND h.phone_id = p.id);

-- name: InsertCrashReport :exec
-- Sending a report again changes nothing.
INSERT INTO crash_reports (id, org_id, source, version, platform, screen, message, stack, happened_at, received_at, user_id, phone_id)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)
ON CONFLICT (org_id, id) DO NOTHING;

-- name: CountCrashReportsOf :one
SELECT count(*) FROM crash_reports
WHERE org_id = @org_id AND user_id = @user_id AND received_at > @after AND id <> @except_id;

-- name: GetCrashReportTime :one
SELECT received_at FROM crash_reports WHERE org_id = @org_id AND id = @id;

-- name: ListCrashReports :many
-- The latest first. After the first page, before_time and before_id are those of the last one on the
-- previous page.
SELECT c.id, c.source, c.version, c.platform, c.screen, c.message, c.stack, c.happened_at, c.received_at, c.user_id, p.name AS phone_name
FROM crash_reports c LEFT JOIN phones p ON p.org_id = c.org_id AND p.id = c.phone_id
WHERE c.org_id = @org_id
  AND (sqlc.narg('before_time')::timestamptz IS NULL
    OR (c.received_at, c.id) < (sqlc.narg('before_time'), sqlc.narg('before_id')::uuid))
ORDER BY c.received_at DESC, c.id DESC
LIMIT @max_rows;

-- name: DeleteCrashReportsBefore :execrows
-- In every org.
DELETE FROM crash_reports WHERE received_at < @before;
