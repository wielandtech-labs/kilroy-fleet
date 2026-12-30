-- SPDX-License-Identifier: AGPL-3.0-or-later

-- name: LastReports :many
-- The inspection of each vehicle that was completed last, whatever its type.
SELECT i.id, v.vehicle_id::uuid AS vehicle_id, i.completed_at, t.inspection_type, s.signer_id
FROM unnest(@vehicle_ids::uuid[]) AS v (vehicle_id)
  CROSS JOIN LATERAL (
    SELECT latest.id, latest.org_id, latest.template_version_id, latest.completed_at FROM inspections latest
    WHERE latest.org_id = @org_id AND latest.vehicle_id = v.vehicle_id
    ORDER BY latest.completed_at DESC, latest.id DESC
    LIMIT 1
  ) i
  JOIN template_versions t ON t.org_id = i.org_id AND t.id = i.template_version_id
  JOIN signatures s ON s.org_id = i.org_id AND s.inspection_id = i.id;

-- name: ListReportedDefects :many
-- What some inspections reported, with the names from their templates, and the defect that
-- tracks each of these reports as it is now.
SELECT a.inspection_id, d.id, d.revision, d.status, d.severity, d.reported_at,
  (zone->>'name')::text AS zone_name, (component->>'name')::text AS component_name, a.defect_note::text AS note
FROM answers a
  JOIN defects d ON d.org_id = a.org_id AND d.id = a.tracked_defect_id
  JOIN inspections i ON i.org_id = a.org_id AND i.id = a.inspection_id
  JOIN template_versions t ON t.org_id = i.org_id AND t.id = i.template_version_id
  CROSS JOIN jsonb_array_elements(t.content->'zones') AS zone
  CROSS JOIN jsonb_array_elements(zone->'components') AS component
WHERE a.org_id = @org_id AND a.inspection_id = ANY(@inspection_ids::uuid[]) AND (component->>'id')::uuid = a.component_id
ORDER BY d.severity <> 'safety', d.reported_at, d.id, a.id;

-- name: ListUnreviewedDefects :many
-- Defects that are certified, but that no driver has reviewed since.
SELECT d.vehicle_id, d.id, d.revision, d.status, d.severity, d.reported_at, d.zone_name, d.component_name, e.text AS note
FROM defects d JOIN defect_events e ON e.org_id = d.org_id AND e.defect_id = d.id AND e.number = 1
WHERE d.org_id = @org_id AND d.vehicle_id = ANY(@vehicle_ids::uuid[]) AND d.status = 'resolved'
ORDER BY d.severity <> 'safety', d.reported_at, d.id;

-- name: ListReportAmendments :many
SELECT id, inspection_id, author_id, created_at, text FROM amendments
WHERE org_id = @org_id AND inspection_id = ANY(@inspection_ids::uuid[])
ORDER BY created_at, id;

-- name: InsertReportReview :exec
INSERT INTO report_reviews (id, org_id, vehicle_id, report_id, amendment_ids, fleet_synced_at, signer_id, signed_at, statement,
  record_sha256, phone_time_at_sync, received_at, reviewed_at)
VALUES (@id, @org_id, @vehicle_id, @report_id, @amendment_ids, @fleet_synced_at, @signer_id, @signed_at, @statement,
  @record_sha256, @phone_time_at_sync, @received_at, @reviewed_at);

-- name: InsertReportReviewDefect :batchexec
INSERT INTO report_review_defects (org_id, review_id, defect_id, revision) VALUES (@org_id, @review_id, @defect_id, @revision);

-- name: GetReportReview :one
SELECT id, vehicle_id, report_id, amendment_ids, fleet_synced_at, signer_id, signed_at, statement,
  record_sha256, phone_time_at_sync, received_at, reviewed_at
FROM report_reviews WHERE org_id = @org_id AND id = @id;

-- name: ListReportReviewDefects :many
SELECT defect_id, revision FROM report_review_defects WHERE org_id = @org_id AND review_id = @review_id ORDER BY defect_id;

-- name: ListReviewsOfReport :many
-- The vehicle is there because a phone names the report, and nothing checks that they belong together.
SELECT id FROM report_reviews
WHERE org_id = @org_id AND report_id = @report_id AND vehicle_id = @vehicle_id
ORDER BY reviewed_at, id;
