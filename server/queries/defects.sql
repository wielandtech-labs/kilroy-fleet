-- SPDX-License-Identifier: AGPL-3.0-or-later

-- name: InsertDefect :exec
INSERT INTO defects (id, org_id, vehicle_id, component_id, zone_name, component_name, reported_at, status, severity, revision)
VALUES (@id, @org_id, @vehicle_id, @component_id, @zone_name, @component_name, @reported_at, @status, @severity, @revision);

-- name: UpdateDefect :exec
UPDATE defects SET status = @status, severity = @severity, assignee_id = @assignee_id, revision = @revision
WHERE org_id = @org_id AND id = @id;

-- name: InsertDefectEvent :exec
INSERT INTO defect_events (org_id, defect_id, number, kind, actor_id, at, status, severity, assignee_id, text, inspection_id, photo_ids, no_photo_reason, work, certification_id, review_id)
VALUES (@org_id, @defect_id, @number, @kind, @actor_id, @at, @status, @severity, @assignee_id, @text, @inspection_id, @photo_ids, @no_photo_reason, @work, @certification_id, @review_id);

-- name: GetDefect :one
SELECT d.id, d.vehicle_id, d.component_id, d.zone_name, d.component_name, d.reported_at, d.status, d.severity, d.assignee_id, d.revision,
  e.actor_id, e.inspection_id, e.text, e.photo_ids, e.no_photo_reason
FROM defects d JOIN defect_events e ON e.org_id = d.org_id AND e.defect_id = d.id AND e.number = 1
WHERE d.org_id = @org_id AND d.id = @id;

-- name: ListDefects :many
-- Safety defects first, and then the oldest, or just the newest first. After the first page, the
-- after values are those of the last defect on the previous page. CountDefects has the same filters.
SELECT d.id, d.vehicle_id, d.component_id, d.zone_name, d.component_name, d.reported_at, d.status, d.severity, d.assignee_id, d.revision,
  e.actor_id, e.inspection_id, e.text, e.photo_ids, e.no_photo_reason
FROM defects d
  JOIN defect_events e ON e.org_id = d.org_id AND e.defect_id = d.id AND e.number = 1
  JOIN vehicles v ON v.org_id = d.org_id AND v.id = d.vehicle_id
WHERE d.org_id = @org_id
  AND (sqlc.narg('statuses')::text[] IS NULL OR d.status = ANY(sqlc.narg('statuses')))
  AND (sqlc.narg('severity')::text IS NULL OR d.severity = sqlc.narg('severity'))
  AND (sqlc.narg('site_id')::uuid IS NULL OR v.site_id = sqlc.narg('site_id'))
  AND (sqlc.narg('vehicle_id')::uuid IS NULL OR d.vehicle_id = sqlc.narg('vehicle_id'))
  AND (sqlc.narg('component_id')::uuid IS NULL OR d.component_id = sqlc.narg('component_id'))
  AND (sqlc.narg('component_name')::text IS NULL OR strpos(lower(d.component_name), lower(sqlc.narg('component_name'))) > 0)
  AND (sqlc.narg('assignee_id')::uuid IS NULL OR d.assignee_id = sqlc.narg('assignee_id'))
  AND (sqlc.narg('from_time')::timestamptz IS NULL OR d.reported_at >= sqlc.narg('from_time'))
  AND (sqlc.narg('to_time')::timestamptz IS NULL OR d.reported_at < sqlc.narg('to_time'))
  AND (sqlc.narg('after_time')::timestamptz IS NULL OR CASE WHEN @newest::boolean
    THEN (d.reported_at, d.id) < (sqlc.narg('after_time'), sqlc.narg('after_id')::uuid)
    ELSE (d.severity <> 'safety', d.reported_at, d.id) > (sqlc.narg('after_minor')::boolean, sqlc.narg('after_time'), sqlc.narg('after_id')::uuid) END)
ORDER BY
  CASE WHEN NOT @newest THEN d.severity <> 'safety' END, CASE WHEN NOT @newest THEN d.reported_at END, CASE WHEN NOT @newest THEN d.id END,
  d.reported_at DESC, d.id DESC
LIMIT @max_rows;

-- name: CountDefects :one
-- The filters are those of ListDefects.
SELECT count(*) FILTER (WHERE d.status IN ('open', 'in_progress', 'waiting_parts')) AS pending,
  count(*) FILTER (WHERE d.status IN ('resolved', 'closed')) AS fixed
FROM defects d JOIN vehicles v ON v.org_id = d.org_id AND v.id = d.vehicle_id
WHERE d.org_id = @org_id
  AND (sqlc.narg('severity')::text IS NULL OR d.severity = sqlc.narg('severity'))
  AND (sqlc.narg('site_id')::uuid IS NULL OR v.site_id = sqlc.narg('site_id'))
  AND (sqlc.narg('vehicle_id')::uuid IS NULL OR d.vehicle_id = sqlc.narg('vehicle_id'))
  AND (sqlc.narg('component_id')::uuid IS NULL OR d.component_id = sqlc.narg('component_id'))
  AND (sqlc.narg('component_name')::text IS NULL OR strpos(lower(d.component_name), lower(sqlc.narg('component_name'))) > 0)
  AND (sqlc.narg('assignee_id')::uuid IS NULL OR d.assignee_id = sqlc.narg('assignee_id'))
  AND (sqlc.narg('from_time')::timestamptz IS NULL OR d.reported_at >= sqlc.narg('from_time'))
  AND (sqlc.narg('to_time')::timestamptz IS NULL OR d.reported_at < sqlc.narg('to_time'));

-- name: ListDefectEvents :many
SELECT number, kind, actor_id, at, status, severity, assignee_id, text, inspection_id, photo_ids, no_photo_reason, work, certification_id, review_id FROM defect_events
WHERE org_id = @org_id AND defect_id = @defect_id
ORDER BY number;

-- name: InsertCertification :exec
INSERT INTO certifications (id, org_id, defect_id, event_number, kind, reason, statement, statement_version, signer_id, signed_at, record_sha256)
VALUES (@id, @org_id, @defect_id, @event_number, @kind, @reason, @statement, @statement_version, @signer_id, @signed_at, @record_sha256);

-- name: ListCertifications :many
SELECT defect_id, id, event_number, kind, reason, statement, statement_version, signer_id, signed_at, record_sha256 FROM certifications
WHERE org_id = @org_id AND defect_id = ANY(@defect_ids::uuid[])
ORDER BY defect_id, event_number;

-- name: ComponentNames :one
-- The names that a component of a vehicle type, and its zone, were last published with.
SELECT (zone->>'name')::text AS zone_name,
  (jsonb_path_query_first(zone, '$.components[*] ? (@.id == $id).name', jsonb_build_object('id', @component_id::text))#>>'{}')::text AS component_name
FROM template_versions v, jsonb_array_elements(v.content->'zones') AS zone
WHERE v.org_id = @org_id AND v.type_id = @type_id
  AND zone->'components' @> jsonb_build_array(jsonb_build_object('id', @component_id::text))
ORDER BY v.published_at DESC, v.id DESC
LIMIT 1;
