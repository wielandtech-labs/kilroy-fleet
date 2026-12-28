-- SPDX-License-Identifier: AGPL-3.0-or-later

-- name: ListSchedules :many
SELECT id, site_id, vehicle_id, weekdays, inspections FROM schedules
WHERE org_id = @org_id AND id > @after_id
  AND (sqlc.narg('site_id')::uuid IS NULL OR site_id = sqlc.narg('site_id'))
  AND (sqlc.narg('vehicle_id')::uuid IS NULL OR vehicle_id = sqlc.narg('vehicle_id'))
ORDER BY id
LIMIT @max_rows;

-- name: InsertSchedule :exec
INSERT INTO schedules (id, org_id, site_id, vehicle_id, weekdays, inspections)
VALUES (@id, @org_id, sqlc.narg('site_id'), sqlc.narg('vehicle_id'), @weekdays, @inspections);

-- name: UpdateSchedule :exec
UPDATE schedules SET weekdays = @weekdays, inspections = @inspections WHERE org_id = @org_id AND id = @id;

-- name: DeleteSchedule :exec
DELETE FROM schedules WHERE org_id = @org_id AND id = @id;

-- name: ListSiteHolidays :many
SELECT id, site_id, day, name FROM site_holidays
WHERE org_id = @org_id AND id > @after_id
  AND (sqlc.narg('site_id')::uuid IS NULL OR site_id = sqlc.narg('site_id'))
ORDER BY id
LIMIT @max_rows;

-- name: GetSiteHoliday :one
SELECT id, site_id, day, name FROM site_holidays WHERE org_id = @org_id AND id = @id;

-- name: InsertSiteHoliday :exec
INSERT INTO site_holidays (id, org_id, site_id, day, name) VALUES (@id, @org_id, @site_id, @day, @name);

-- name: DeleteSiteHoliday :exec
DELETE FROM site_holidays WHERE org_id = @org_id AND id = @id;

-- name: ListUnusedDays :many
SELECT id, vehicle_id, day, reason FROM unused_days
WHERE org_id = @org_id AND id > @after_id
  AND (sqlc.narg('vehicle_id')::uuid IS NULL OR vehicle_id = sqlc.narg('vehicle_id'))
ORDER BY id
LIMIT @max_rows;

-- name: GetUnusedDay :one
SELECT id, vehicle_id, day, reason FROM unused_days WHERE org_id = @org_id AND id = @id;

-- name: InsertUnusedDay :exec
INSERT INTO unused_days (id, org_id, vehicle_id, day, reason) VALUES (@id, @org_id, @vehicle_id, @day, @reason);

-- name: DeleteUnusedDay :exec
DELETE FROM unused_days WHERE org_id = @org_id AND id = @id;

-- name: ListVehiclesToSchedule :many
-- Retired vehicles too, because their future rows have to go.
SELECT v.id, v.site_id, s.time_zone, v.status = 'active' AS active, t.inspection_types
FROM vehicles v
  JOIN sites s ON s.org_id = v.org_id AND s.id = v.site_id
  JOIN vehicle_types t ON t.org_id = v.org_id AND t.id = v.type_id
WHERE v.org_id = @org_id AND (sqlc.narg('vehicle_id')::uuid IS NULL OR v.id = sqlc.narg('vehicle_id'));

-- name: ListHolidaysFrom :many
SELECT site_id, day FROM site_holidays WHERE org_id = @org_id AND day >= @from_day;

-- name: ListUnusedDaysFrom :many
SELECT vehicle_id, day FROM unused_days
WHERE org_id = @org_id AND day >= @from_day
  AND (sqlc.narg('vehicle_id')::uuid IS NULL OR vehicle_id = sqlc.narg('vehicle_id'));

-- name: ListExpectedInspectionsFrom :many
SELECT id, vehicle_id, inspection_type, day, site_id, time_zone, deadline_at, grace_ends_at, status
FROM expected_inspections
WHERE org_id = @org_id AND day >= @from_day
  AND (sqlc.narg('vehicle_id')::uuid IS NULL OR vehicle_id = sqlc.narg('vehicle_id'));

-- name: ListExpectedTimeZones :many
-- The time zones of the rows on a day, for one vehicle or for all that are at a site now.
SELECT DISTINCT e.time_zone
FROM expected_inspections e JOIN vehicles v ON v.org_id = e.org_id AND v.id = e.vehicle_id
WHERE e.org_id = @org_id AND e.day = @day AND v.site_id = @site_id
  AND (sqlc.narg('vehicle_id')::uuid IS NULL OR v.id = sqlc.narg('vehicle_id'));

-- name: InsertExpectedInspection :batchexec
INSERT INTO expected_inspections (id, org_id, vehicle_id, inspection_type, day, site_id, time_zone, deadline_at, grace_ends_at)
VALUES (@id, @org_id, @vehicle_id, @inspection_type, @day, @site_id, @time_zone, @deadline_at, @grace_ends_at);

-- name: DeleteExpectedInspections :exec
DELETE FROM expected_inspections WHERE org_id = @org_id AND id = ANY(@ids::uuid[]) AND status = 'due';
