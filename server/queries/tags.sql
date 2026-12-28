-- SPDX-License-Identifier: AGPL-3.0-or-later

-- name: InsertTags :exec
INSERT INTO tags (id, org_id, public_id, status, created_at)
SELECT unnest(@ids::uuid[]), @org_id, unnest(@public_ids::text[]), 'unassigned', @created_at;

-- name: ListTags :many
SELECT id, public_id, status, created_at, retired_at, retired_reason FROM tags
WHERE org_id = @org_id AND id > @after_id
  AND (sqlc.narg('status')::text IS NULL OR status = sqlc.narg('status'))
ORDER BY id
LIMIT @max_rows;

-- name: GetTags :many
SELECT id, public_id, status, created_at, retired_at, retired_reason FROM tags
WHERE org_id = @org_id AND id = ANY(@ids::uuid[]);

-- name: GetTagByPublicID :one
SELECT id, public_id, status, created_at, retired_at, retired_reason FROM tags
WHERE org_id = @org_id AND public_id = @public_id;

-- name: SetTagStatus :exec
UPDATE tags SET status = @status, retired_at = @retired_at, retired_reason = @retired_reason
WHERE org_id = @org_id AND id = @id;

-- name: InsertTagAssignment :exec
INSERT INTO tag_assignments (id, org_id, tag_id, vehicle_id, zone_id, started_at)
VALUES (@id, @org_id, @tag_id, @vehicle_id, @zone_id, @started_at);

-- name: EndTagAssignment :exec
UPDATE tag_assignments SET ended_at = @ended_at WHERE org_id = @org_id AND id = @id AND ended_at IS NULL;

-- name: ListTagAssignments :many
-- At a given time, a zone has at most one assignment, and so has a tag.
SELECT id, tag_id, vehicle_id, zone_id, started_at, ended_at FROM tag_assignments
WHERE org_id = @org_id AND id > @after_id
  AND (sqlc.narg('tag_id')::uuid IS NULL OR tag_id = sqlc.narg('tag_id'))
  AND (sqlc.narg('vehicle_id')::uuid IS NULL OR vehicle_id = sqlc.narg('vehicle_id'))
  AND (sqlc.narg('zone_id')::uuid IS NULL OR zone_id = sqlc.narg('zone_id'))
  AND (sqlc.narg('at')::timestamptz IS NULL
    OR started_at <= sqlc.narg('at') AND (ended_at IS NULL OR ended_at > sqlc.narg('at')))
ORDER BY id
LIMIT @max_rows;

-- name: OpenTagAssignments :many
-- The current assignments of the given tags and of everything on the given vehicles.
SELECT id, tag_id, vehicle_id, zone_id, started_at, ended_at FROM tag_assignments
WHERE org_id = @org_id AND ended_at IS NULL
  AND (tag_id = ANY(@tag_ids::uuid[]) OR vehicle_id = ANY(@vehicle_ids::uuid[]));

-- name: LastTagChange :one
-- When any of the tags, or the zone, last changed. 1970 if they never did.
SELECT coalesce(max(greatest(started_at, ended_at)), 'epoch')::timestamptz AS at FROM tag_assignments
WHERE org_id = @org_id
  AND (tag_id = ANY(@tag_ids::uuid[]) OR vehicle_id = @vehicle_id AND zone_id = @zone_id);

-- name: ListVehiclesForTags :many
-- Active vehicles, and retired ones that still hold a tag.
SELECT v.id, v.type_id, v.status FROM vehicles v
WHERE v.org_id = @org_id AND v.id > @after_id
  AND (v.status = 'active' OR EXISTS (
    SELECT 1 FROM tag_assignments a WHERE a.org_id = v.org_id AND a.vehicle_id = v.id AND a.ended_at IS NULL))
  AND (sqlc.narg('vehicle_id')::uuid IS NULL OR v.id = sqlc.narg('vehicle_id'))
ORDER BY v.id
LIMIT @max_rows;

-- name: CurrentTemplateVersions :many
-- The latest version for each inspection type that the vehicle types still use.
SELECT DISTINCT ON (v.type_id, v.inspection_type) v.type_id, v.inspection_type, v.content
FROM template_versions v JOIN vehicle_types t ON t.org_id = v.org_id AND t.id = v.type_id
WHERE v.org_id = @org_id AND v.type_id = ANY(@type_ids::uuid[]) AND v.inspection_type = ANY(t.inspection_types)
ORDER BY v.type_id, v.inspection_type, v.number DESC;

-- name: ZoneNames :many
-- The name that each zone was last published with.
SELECT DISTINCT ON (zone->>'id') (zone->>'id')::uuid AS id, (zone->>'name')::text AS name
FROM template_versions v, jsonb_array_elements(v.content->'zones') AS zone
WHERE v.org_id = @org_id AND (zone->>'id')::uuid = ANY(@ids::uuid[])
ORDER BY zone->>'id', v.published_at DESC, v.id DESC;

-- name: UnitNumbers :many
SELECT id, unit_number FROM vehicles WHERE org_id = @org_id AND id = ANY(@ids::uuid[]);
