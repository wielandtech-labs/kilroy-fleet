-- SPDX-License-Identifier: AGPL-3.0-or-later

-- name: CountZones :one
SELECT count(*) FROM zones WHERE org_id = @org_id AND type_id = @type_id AND id = ANY(@ids::uuid[]);

-- name: InsertZones :exec
INSERT INTO zones (id, org_id, type_id) SELECT unnest(@ids::uuid[]), @org_id, @type_id;

-- name: CountComponents :one
SELECT count(*) FROM components WHERE org_id = @org_id AND type_id = @type_id AND id = ANY(@ids::uuid[]);

-- name: InsertComponents :exec
INSERT INTO components (id, org_id, type_id) SELECT unnest(@ids::uuid[]), @org_id, @type_id;

-- name: ListTemplateDrafts :many
SELECT id, type_id, inspection_type, revision, updated_at FROM template_drafts
WHERE org_id = @org_id AND id > @after_id
  AND (sqlc.narg('type_id')::uuid IS NULL OR type_id = sqlc.narg('type_id'))
  AND (sqlc.narg('inspection_type')::text IS NULL OR inspection_type = sqlc.narg('inspection_type'))
ORDER BY id
LIMIT @max_rows;

-- name: TemplatesOfType :many
-- The latest version and the draft for each inspection type, versions first.
SELECT t.inspection_type, t.content FROM (
  (SELECT DISTINCT ON (v.inspection_type) v.inspection_type, v.content, 1 AS place
   FROM template_versions v WHERE v.org_id = @org_id AND v.type_id = @type_id
   ORDER BY v.inspection_type, v.number DESC)
  UNION ALL
  SELECT d.inspection_type, d.content, 2 AS place
  FROM template_drafts d WHERE d.org_id = @org_id AND d.type_id = @type_id
) t
ORDER BY t.place, t.inspection_type;

-- name: GetTemplateDraft :one
SELECT id, type_id, inspection_type, revision, updated_at, content FROM template_drafts
WHERE org_id = $1 AND id = $2;

-- name: InsertTemplateDraft :exec
INSERT INTO template_drafts (id, org_id, type_id, inspection_type, revision, content, updated_at)
VALUES ($1, $2, $3, $4, $5, $6, $7);

-- name: UpdateTemplateDraft :exec
UPDATE template_drafts SET revision = @revision, content = @content, updated_at = @updated_at
WHERE org_id = @org_id AND id = @id;

-- name: DeleteTemplateDraft :exec
DELETE FROM template_drafts WHERE org_id = $1 AND id = $2;

-- name: ListTemplateVersions :many
SELECT id, type_id, inspection_type, number, rule_set, published_at FROM template_versions
WHERE org_id = @org_id AND id > @after_id
  AND (sqlc.narg('type_id')::uuid IS NULL OR type_id = sqlc.narg('type_id'))
  AND (sqlc.narg('inspection_type')::text IS NULL OR inspection_type = sqlc.narg('inspection_type'))
ORDER BY id
LIMIT @max_rows;

-- name: GetTemplateVersion :one
SELECT id, type_id, inspection_type, number, rule_set, published_at, content FROM template_versions
WHERE org_id = $1 AND id = $2;

-- name: LastTemplateVersionNumber :one
-- Zero before the first version.
SELECT coalesce(max(number), 0)::integer AS number FROM template_versions
WHERE org_id = @org_id AND type_id = @type_id AND inspection_type = @inspection_type;

-- name: InsertTemplateVersion :exec
INSERT INTO template_versions (id, org_id, type_id, inspection_type, number, rule_set, content, published_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8);
