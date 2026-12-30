-- SPDX-License-Identifier: AGPL-3.0-or-later

-- name: ZoneTaggedAfter :one
-- When a zone first got a tag after a time.
SELECT started_at FROM tag_assignments
WHERE org_id = @org_id AND vehicle_id = @vehicle_id AND zone_id = @zone_id AND started_at > @after
ORDER BY started_at
LIMIT 1;

-- name: TagRepairTaskAfter :one
-- The first task of a zone that was closed after a time, or else the open one.
SELECT id, closed_at FROM tag_repair_tasks
WHERE org_id = @org_id AND vehicle_id = @vehicle_id AND zone_id = @zone_id AND (closed_at IS NULL OR closed_at > @after)
ORDER BY closed_at NULLS LAST
LIMIT 1;

-- name: InsertTagRepairTask :exec
INSERT INTO tag_repair_tasks (id, org_id, vehicle_id, zone_id) VALUES (@id, @org_id, @vehicle_id, @zone_id);

-- name: InsertTagReport :exec
INSERT INTO tag_reports (org_id, scan_id, task_id, reported_at) VALUES (@org_id, @scan_id, @task_id, @reported_at);

-- name: GetTagRepairTask :one
SELECT vehicle_id, zone_id, closed_at FROM tag_repair_tasks WHERE org_id = @org_id AND id = @id;

-- name: OpenTagRepairTask :many
-- The open task of a zone, if it has one.
SELECT id FROM tag_repair_tasks
WHERE org_id = @org_id AND vehicle_id = @vehicle_id AND zone_id = @zone_id AND closed_at IS NULL;

-- name: CloseTagRepairTask :exec
UPDATE tag_repair_tasks SET closed_at = @closed_at, closed_by = @closed_by, new_tag_id = @new_tag_id, closed_reason = @closed_reason
WHERE org_id = @org_id AND id = @id AND closed_at IS NULL;

-- name: ListTagRepairTasks :many
-- Open ones on active vehicles, with their latest report and the photos of the latest report
-- that has any.
SELECT k.id, k.vehicle_id, k.zone_id, c.reports, c.first_reported_at, last.reported_at AS last_reported_at,
  last.no_scan_reason::text AS last_reason, last.inspection_id AS last_inspection_id, coalesce(pictured.photo_ids, '{}')::uuid[] AS photo_ids
FROM tag_repair_tasks k
  JOIN vehicles v ON v.org_id = k.org_id AND v.id = k.vehicle_id
  CROSS JOIN LATERAL (
    SELECT count(*) AS reports, min(r.reported_at)::timestamptz AS first_reported_at
    FROM tag_reports r WHERE r.org_id = k.org_id AND r.task_id = k.id
  ) c
  CROSS JOIN LATERAL (
    SELECT r.reported_at, s.no_scan_reason, s.inspection_id
    FROM tag_reports r JOIN zone_scans s ON s.org_id = r.org_id AND s.id = r.scan_id
    WHERE r.org_id = k.org_id AND r.task_id = k.id
    ORDER BY r.reported_at DESC, r.scan_id DESC
    LIMIT 1
  ) last
  LEFT JOIN LATERAL (
    SELECT s.photo_ids
    FROM tag_reports r JOIN zone_scans s ON s.org_id = r.org_id AND s.id = r.scan_id
    WHERE r.org_id = k.org_id AND r.task_id = k.id AND s.photo_ids <> '{}'
    ORDER BY r.reported_at DESC, r.scan_id DESC
    LIMIT 1
  ) pictured ON true
WHERE k.org_id = @org_id AND k.id > @after_id AND k.closed_at IS NULL AND v.status = 'active'
ORDER BY k.id
LIMIT @max_rows;
