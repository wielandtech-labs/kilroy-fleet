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

-- name: ListExpectedInspections :many
SELECT e.id, e.vehicle_id, e.site_id, e.inspection_type, e.day, e.time_zone, e.deadline_at, e.grace_ends_at, e.status,
  e.inspection_id, i.completed_at, i.received_at
FROM expected_inspections e LEFT JOIN inspections i ON i.org_id = e.org_id AND i.id = e.inspection_id
WHERE e.org_id = @org_id AND e.id > @after_id
  AND (sqlc.narg('day')::date IS NULL OR e.day = sqlc.narg('day'))
  AND (sqlc.narg('site_id')::uuid IS NULL OR e.site_id = sqlc.narg('site_id'))
  AND (sqlc.narg('vehicle_id')::uuid IS NULL OR e.vehicle_id = sqlc.narg('vehicle_id'))
  AND (sqlc.narg('status')::text IS NULL OR e.status = sqlc.narg('status'))
ORDER BY e.id
LIMIT @max_rows;

-- name: GetExpectedInspection :one
SELECT e.id, e.vehicle_id, e.site_id, e.inspection_type, e.day, e.time_zone, e.deadline_at, e.grace_ends_at, e.status,
  e.inspection_id, i.completed_at, i.received_at
FROM expected_inspections e LEFT JOIN inspections i ON i.org_id = e.org_id AND i.id = e.inspection_id
WHERE e.org_id = @org_id AND e.id = @id;

-- name: ListExpectedInspectionChanges :many
SELECT number, from_status, to_status, cause, inspection_id, actor_id, reason, changed_at
FROM expected_inspection_changes
WHERE org_id = @org_id AND expected_inspection_id = @expected_inspection_id
ORDER BY number;

-- name: ListExpectedToMatch :many
-- The rows of one vehicle and inspection type on a range of days, with the time at which the
-- inspection that they have was completed. The earliest day comes first.
SELECT e.id, e.day, e.time_zone, e.deadline_at, e.status, i.completed_at
FROM expected_inspections e LEFT JOIN inspections i ON i.org_id = e.org_id AND i.id = e.inspection_id
WHERE e.org_id = @org_id AND e.vehicle_id = @vehicle_id AND e.inspection_type = @inspection_type
  AND e.day BETWEEN @from_day AND @to_day
ORDER BY e.day;

-- name: MatchExpectedInspection :exec
UPDATE expected_inspections SET status = @status, inspection_id = @inspection_id::uuid WHERE org_id = @org_id AND id = @id;

-- name: SetExpectedStatus :exec
UPDATE expected_inspections SET status = @status WHERE org_id = @org_id AND id = @id;

-- name: InsertExpectedInspectionChange :exec
INSERT INTO expected_inspection_changes (org_id, expected_inspection_id, number, from_status, to_status, cause, inspection_id, actor_id, reason, changed_at)
SELECT @org_id, @expected_inspection_id, coalesce(max(c.number), 0) + 1, @from_status, @to_status, @cause,
  sqlc.narg('inspection_id'), sqlc.narg('actor_id'), sqlc.narg('reason'), @changed_at
FROM expected_inspection_changes c
WHERE c.org_id = @org_id AND c.expected_inspection_id = @expected_inspection_id;

-- name: MarkMissedInspections :execrows
-- Rows that are due have no inspection. Remembers the deadlines, for ListDeadlinesToAnnounce.
WITH missed AS (
  UPDATE expected_inspections e SET status = 'missed'
  WHERE e.org_id = @org_id AND e.status = 'due' AND e.grace_ends_at <= @now
  RETURNING e.org_id, e.id, e.site_id, e.deadline_at
), deadlines AS (
  INSERT INTO missed_deadlines (org_id, site_id, deadline_at)
  SELECT DISTINCT org_id, site_id, deadline_at FROM missed
  ON CONFLICT DO NOTHING
)
INSERT INTO expected_inspection_changes (org_id, expected_inspection_id, number, from_status, to_status, cause, changed_at)
SELECT m.org_id, m.id, 1 + (
  SELECT coalesce(max(c.number), 0) FROM expected_inspection_changes c
  WHERE c.org_id = m.org_id AND c.expected_inspection_id = m.id
), 'due', 'missed', 'grace_ended', @now
FROM missed m;

-- name: ListDeadlinesToAnnounce :many
-- Waits for the vehicles of the site that have a longer grace period after the same deadline.
SELECT m.site_id, m.deadline_at, s.name AS site_name, s.time_zone
FROM missed_deadlines m JOIN sites s ON s.org_id = m.org_id AND s.id = m.site_id
WHERE m.org_id = @org_id AND NOT m.announced AND NOT EXISTS (
  SELECT FROM expected_inspections e
  WHERE e.org_id = m.org_id AND e.site_id = m.site_id AND e.deadline_at = m.deadline_at AND e.status = 'due'
)
ORDER BY m.deadline_at, m.site_id;

-- name: ListMissedAtDeadline :many
SELECT e.id, e.day, e.inspection_type, e.vehicle_id, v.unit_number
FROM expected_inspections e JOIN vehicles v ON v.org_id = e.org_id AND v.id = e.vehicle_id
WHERE e.org_id = @org_id AND e.site_id = @site_id AND e.deadline_at = @deadline_at AND e.status = 'missed'
ORDER BY v.unit_number, e.inspection_type, e.id;

-- name: MarkDeadlineAnnounced :exec
UPDATE missed_deadlines SET announced = true WHERE org_id = @org_id AND site_id = @site_id AND deadline_at = @deadline_at;
