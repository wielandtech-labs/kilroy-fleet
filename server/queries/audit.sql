-- SPDX-License-Identifier: AGPL-3.0-or-later

-- name: InsertAuditEntry :exec
INSERT INTO audit_entries (id, org_id, at, actor_kind, actor_id, action, target_kind, target_id, before, after)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10);

-- name: GetAuditEntryTime :one
SELECT at FROM audit_entries WHERE org_id = @org_id AND id = @id;

-- name: ListAuditEntries :many
-- The latest first. After the first page, before_time and before_id are those of the last entry on
-- the previous page. An entry about a record of a vehicle does not always name the vehicle, so the
-- record does, unless the retention job has removed it.
SELECT e.id, e.at, e.actor_kind, e.actor_id, e.action, e.target_kind, e.target_id, e.before, e.after, v.id AS vehicle_id
FROM (
  SELECT * FROM audit_entries a
  WHERE a.org_id = @org_id
    AND (sqlc.narg('from_time')::timestamptz IS NULL OR a.at >= sqlc.narg('from_time'))
    AND (sqlc.narg('until_time')::timestamptz IS NULL OR a.at < sqlc.narg('until_time'))
    AND (sqlc.narg('actor_id')::uuid IS NULL OR a.actor_id = sqlc.narg('actor_id'))
    AND (sqlc.narg('actor_kind')::text IS NULL OR a.actor_kind = sqlc.narg('actor_kind'))
    AND (sqlc.narg('action')::text IS NULL OR a.action = sqlc.narg('action'))
    AND (sqlc.narg('target_id')::uuid IS NULL OR a.target_id = sqlc.narg('target_id'))
    AND (sqlc.narg('before_time')::timestamptz IS NULL
      OR (a.at, a.id) < (sqlc.narg('before_time'), sqlc.narg('before_id')::uuid))
  ORDER BY a.at DESC, a.id DESC
  LIMIT @max_rows
) e
  LEFT JOIN defects d ON e.target_kind = 'defect' AND d.org_id = e.org_id AND d.id = e.target_id
  LEFT JOIN inspections i ON e.target_kind = 'inspection' AND i.org_id = e.org_id AND i.id = e.target_id
  LEFT JOIN vehicles v ON v.org_id = e.org_id AND v.id = CASE
    WHEN e.target_kind = 'vehicle' THEN e.target_id
    ELSE coalesce(d.vehicle_id, i.vehicle_id, (e.after->>'vehicle_id')::uuid, (e.before->>'vehicle_id')::uuid)
  END
ORDER BY e.at DESC, e.id DESC;
