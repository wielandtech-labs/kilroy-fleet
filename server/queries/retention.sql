-- SPDX-License-Identifier: AGPL-3.0-or-later

-- name: GetRetention :one
-- Without a number of months, everything is kept. With the time of a backup, removal is paused.
SELECT keep_months, restored_backup_at FROM orgs WHERE id = $1;

-- name: SetKeepMonths :exec
UPDATE orgs SET keep_months = sqlc.narg('keep_months') WHERE id = @id;

-- name: ResumeRemoval :exec
UPDATE orgs SET restored_backup_at = NULL WHERE id = $1;

-- name: CountRemovable :one
-- What a run of the retention job would remove at a time, if records were kept for some months.
-- A photo counts if only these records name it. The columns that name photos are those of
-- ListUnusedPhotos.
WITH gone AS MATERIALIZED (
  SELECT r.kind::text AS kind, r.id::uuid AS id, r.day::date AS day
  FROM removable_records(@org_id::uuid, sqlc.narg('months')::integer, @moment::timestamptz, NULL::uuid) r
), gone_inspections AS MATERIALIZED (
  SELECT id FROM gone WHERE kind = 'inspection'
), gone_defects AS MATERIALIZED (
  SELECT id FROM gone WHERE kind = 'defect'
), named AS (
  SELECT unnest(s.photo_ids) AS id FROM gone_inspections g JOIN zone_scans s ON s.org_id = @org_id AND s.inspection_id = g.id
  UNION
  SELECT unnest(a.defect_photo_ids) FROM gone_inspections g JOIN answers a ON a.org_id = @org_id AND a.inspection_id = g.id
  UNION
  SELECT unnest(e.photo_ids) FROM gone_defects g JOIN defect_events e ON e.org_id = @org_id AND e.defect_id = g.id
)
SELECT count(*) FILTER (WHERE g.kind = 'inspection') AS inspections,
  count(*) FILTER (WHERE g.kind = 'defect') AS defects,
  count(*) FILTER (WHERE g.kind = 'report_review') AS report_reviews,
  count(*) FILTER (WHERE g.kind = 'expected_inspection') AS expected_inspections,
  (SELECT count(*) FROM named n JOIN photos p ON p.org_id = @org_id AND p.id = n.id
   WHERE NOT EXISTS (SELECT FROM zone_scans r WHERE r.org_id = @org_id AND r.photo_ids @> ARRAY[p.id] AND r.inspection_id NOT IN (SELECT id FROM gone_inspections))
     AND NOT EXISTS (SELECT FROM answers r WHERE r.org_id = @org_id AND r.defect_photo_ids @> ARRAY[p.id] AND r.inspection_id NOT IN (SELECT id FROM gone_inspections))
     AND NOT EXISTS (SELECT FROM defect_events r WHERE r.org_id = @org_id AND r.photo_ids @> ARRAY[p.id] AND r.defect_id NOT IN (SELECT id FROM gone_defects))
  )::bigint AS photos
FROM gone g;

-- name: ListVehiclesToClean :many
-- The vehicles with something to remove. There are none while removal is paused.
SELECT DISTINCT r.vehicle_id::uuid AS vehicle_id
FROM orgs o CROSS JOIN LATERAL removable_records(o.id, o.keep_months, @moment::timestamptz, NULL::uuid) r
WHERE o.id = @org_id AND o.restored_backup_at IS NULL
ORDER BY 1;

-- name: RemoveExpiredRecords :one
SELECT r.inspection_count::integer AS inspections, r.defect_count::integer AS defects, r.review_count::integer AS report_reviews,
  r.expected_count::integer AS expected_inspections, r.named_photos::uuid[] AS photo_ids
FROM remove_expired_records(@org_id::uuid, @vehicle_id::uuid, @moment::timestamptz) r;

-- name: InsertLegalHold :exec
INSERT INTO legal_holds (id, org_id, vehicle_id, from_day, to_day, reason, placed_by, placed_at)
VALUES (@id, @org_id, @vehicle_id, @from_day, @to_day, @reason, @placed_by, @placed_at);

-- name: GetLegalHold :one
SELECT id, vehicle_id, from_day, to_day, reason, placed_by, placed_at, released_by, released_at, release_reason
FROM legal_holds WHERE org_id = @org_id AND id = @id;

-- name: ListLegalHolds :many
-- The latest first.
SELECT id, vehicle_id, from_day, to_day, reason, placed_by, placed_at, released_by, released_at, release_reason
FROM legal_holds
WHERE org_id = @org_id AND (sqlc.narg('before_id')::uuid IS NULL OR id < sqlc.narg('before_id'))
ORDER BY id DESC
LIMIT @max_rows;

-- name: ReleaseLegalHold :exec
UPDATE legal_holds SET released_by = @released_by, released_at = @released_at, release_reason = @release_reason
WHERE org_id = @org_id AND id = @id AND released_at IS NULL;
