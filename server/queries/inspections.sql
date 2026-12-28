-- SPDX-License-Identifier: AGPL-3.0-or-later

-- name: WalkaroundDriver :one
SELECT driver_id FROM walkarounds WHERE org_id = @org_id AND id = @id;

-- name: InsertWalkaround :exec
-- Does nothing if the walkaround is there already.
INSERT INTO walkarounds (id, org_id, driver_id, created_at) VALUES (@id, @org_id, @driver_id, @created_at)
ON CONFLICT (org_id, id) DO NOTHING;

-- name: InsertInspection :exec
INSERT INTO inspections (id, org_id, walkaround_id, vehicle_id, template_version_id, phone_time_at_sync, received_at, completed_at)
VALUES (@id, @org_id, @walkaround_id, @vehicle_id, @template_version_id, @phone_time_at_sync, @received_at, @completed_at);

-- name: InsertZoneScan :batchexec
INSERT INTO zone_scans (id, org_id, inspection_id, zone_id, method, raw, no_scan_reason, phone_time, photo_ids)
VALUES (@id, @org_id, @inspection_id, @zone_id, @method, @raw, @no_scan_reason, @phone_time, @photo_ids);

-- name: InsertScanVerdict :batchexec
INSERT INTO scan_verdicts (org_id, scan_id, number, verdict, reasons, flags, judged_at)
VALUES (@org_id, @scan_id, @number, @verdict, @reasons, @flags, @judged_at);

-- name: InsertAnswer :batchexec
INSERT INTO answers (id, org_id, inspection_id, component_id, result, defect_id, defect_note, defect_photo_ids, existing_defect_id, tracked_defect_id)
VALUES (@id, @org_id, @inspection_id, @component_id, @result, @defect_id, @defect_note, @defect_photo_ids, @existing_defect_id, @tracked_defect_id);

-- name: InsertSignature :exec
INSERT INTO signatures (id, org_id, inspection_id, signer_id, signed_at, statement, record_sha256)
VALUES (@id, @org_id, @inspection_id, @signer_id, @signed_at, @statement, @record_sha256);

-- name: InsertAmendment :exec
INSERT INTO amendments (id, org_id, inspection_id, author_id, created_at, text)
VALUES (@id, @org_id, @inspection_id, @author_id, @created_at, @text);

-- name: GetInspection :one
SELECT i.id, i.walkaround_id, i.vehicle_id, i.template_version_id, i.phone_time_at_sync, i.received_at, i.completed_at,
  s.id AS signature_id, s.signer_id, s.signed_at, s.statement, s.record_sha256
FROM inspections i JOIN signatures s ON s.org_id = i.org_id AND s.inspection_id = i.id
WHERE i.org_id = @org_id AND i.id = @id;

-- name: ListZoneScans :many
-- With the latest verdict of each scan. Its number is 0 if there is none.
SELECT s.id, s.zone_id, s.method, s.raw, s.no_scan_reason, s.phone_time, s.photo_ids,
  coalesce(v.number, 0)::integer AS verdict_number, coalesce(v.verdict, 'pending')::text AS verdict,
  coalesce(v.reasons, '{}')::text[] AS reasons, coalesce(v.flags, '{}')::text[] AS flags
FROM zone_scans s LEFT JOIN LATERAL (
  SELECT number, verdict, reasons, flags FROM scan_verdicts
  WHERE org_id = s.org_id AND scan_id = s.id
  ORDER BY number DESC
  LIMIT 1
) v ON true
WHERE s.org_id = @org_id AND s.inspection_id = @inspection_id
ORDER BY s.id;

-- name: ListAnswers :many
SELECT id, component_id, result, defect_id, defect_note, defect_photo_ids, existing_defect_id FROM answers
WHERE org_id = @org_id AND inspection_id = @inspection_id
ORDER BY id;

-- name: ListAmendments :many
SELECT id, author_id, created_at, text FROM amendments
WHERE org_id = @org_id AND inspection_id = @inspection_id
ORDER BY created_at, id;

-- name: ListInspections :many
-- The latest first. After the first page, before_time and before_id are those of the last
-- inspection on the previous page.
SELECT i.id, i.walkaround_id, i.vehicle_id, w.driver_id, i.template_version_id, t.inspection_type, i.completed_at, i.received_at
FROM inspections i
  JOIN walkarounds w ON w.org_id = i.org_id AND w.id = i.walkaround_id
  JOIN template_versions t ON t.org_id = i.org_id AND t.id = i.template_version_id
WHERE i.org_id = @org_id
  AND (sqlc.narg('vehicle_id')::uuid IS NULL OR i.vehicle_id = sqlc.narg('vehicle_id'))
  AND (sqlc.narg('driver_id')::uuid IS NULL OR w.driver_id = sqlc.narg('driver_id'))
  AND (sqlc.narg('walkaround_id')::uuid IS NULL OR i.walkaround_id = sqlc.narg('walkaround_id'))
  AND (sqlc.narg('inspection_type')::text IS NULL OR t.inspection_type = sqlc.narg('inspection_type'))
  AND (sqlc.narg('from_time')::timestamptz IS NULL OR i.completed_at >= sqlc.narg('from_time'))
  AND (sqlc.narg('to_time')::timestamptz IS NULL OR i.completed_at < sqlc.narg('to_time'))
  AND (sqlc.narg('before_time')::timestamptz IS NULL
    OR (i.completed_at, i.id) < (sqlc.narg('before_time'), sqlc.narg('before_id')::uuid))
ORDER BY i.completed_at DESC, i.id DESC
LIMIT @max_rows;

-- name: TagAt :one
-- A tag, and where it was at a time. It was in at most one zone.
SELECT t.id, t.retired_at, t.uid, t.key_version, t.read_key_number, a.vehicle_id, a.zone_id
FROM tags t LEFT JOIN tag_assignments a ON a.org_id = t.org_id AND a.tag_id = t.id
  AND a.started_at <= @at AND (a.ended_at IS NULL OR a.ended_at > @at)
WHERE t.org_id = @org_id AND t.public_id = @public_id;

-- name: UseCounter :exec
-- Does nothing if a scan has used this read of the tag already.
INSERT INTO used_counters (org_id, tag_id, counter, scan_id, scanned_at)
VALUES (@org_id, @tag_id, @counter, @scan_id, @scanned_at)
ON CONFLICT (org_id, tag_id, counter) DO NOTHING;

-- name: GetUsedCounter :one
-- The scan that used a read of a tag, and whether the order of counters disagrees with the
-- order of times between it and any scan judged before it.
SELECT c.scan_id, EXISTS (
  SELECT FROM used_counters o
  WHERE o.org_id = c.org_id AND o.tag_id = c.tag_id AND o.number < c.number
    AND (o.counter < c.counter AND o.scanned_at > c.scanned_at OR o.counter > c.counter AND o.scanned_at < c.scanned_at)
) AS out_of_order
FROM used_counters c
WHERE c.org_id = @org_id AND c.tag_id = @tag_id AND c.counter = @counter;

-- name: ListInspectionIDs :many
-- In the order that they arrived in.
SELECT id FROM inspections WHERE org_id = @org_id ORDER BY received_at, id;

-- name: VehicleHadType :one
-- The audit log has every type that a vehicle was changed from.
SELECT EXISTS (
  SELECT FROM audit_entries
  WHERE org_id = @org_id AND target_kind = 'vehicle' AND target_id = @vehicle_id AND before->>'type_id' = (@type_id::uuid)::text
);
