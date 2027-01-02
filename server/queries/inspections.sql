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
INSERT INTO answers (id, org_id, inspection_id, component_id, result, defect_id, defect_note, defect_photo_ids, no_photo_reason, existing_defect_id, tracked_defect_id)
VALUES (@id, @org_id, @inspection_id, @component_id, @result, @defect_id, @defect_note, @defect_photo_ids, @no_photo_reason, @existing_defect_id, @tracked_defect_id);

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
SELECT id, component_id, result, defect_id, defect_note, defect_photo_ids, no_photo_reason, existing_defect_id, tracked_defect_id FROM answers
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

-- name: ListInspectionLog :many
-- Submitted inspections with what the dashboard filters on, the latest first. If an
-- inspection was expected of the vehicle on that day, even if another one counts for it, the
-- time zone of the expected one decides the day. Otherwise that of the vehicle's site does. From_time and to_time are any times safely around those days, so that the
-- index helps. The level follows the same rules as verdict.Level, and is empty if the template
-- needs no scans.
SELECT i.id, i.vehicle_id, v.site_id, t.inspection_type, i.completed_at,
  coalesce(e.time_zone, s.time_zone)::text AS time_zone, r.result, w.driver_id, l.level,
  coalesce(e.late, false)::boolean AS late
FROM inspections i
  JOIN walkarounds w ON w.org_id = i.org_id AND w.id = i.walkaround_id
  JOIN template_versions t ON t.org_id = i.org_id AND t.id = i.template_version_id
  JOIN vehicles v ON v.org_id = i.org_id AND v.id = i.vehicle_id
  JOIN sites s ON s.org_id = v.org_id AND s.id = v.site_id
  -- The days of two rows can overlap after a change of time zone. The earlier one counts.
  LEFT JOIN LATERAL (
    SELECT x.day, x.time_zone, x.status = 'late' AND x.inspection_id = i.id AS late FROM expected_inspections x
    WHERE x.org_id = i.org_id AND x.vehicle_id = i.vehicle_id AND x.inspection_type = t.inspection_type
      AND x.day BETWEEN (i.completed_at AT TIME ZONE 'UTC')::date - 1 AND (i.completed_at AT TIME ZONE 'UTC')::date + 1
      AND x.day = (i.completed_at AT TIME ZONE x.time_zone)::date
    ORDER BY x.day
    LIMIT 1
  ) e ON true
  CROSS JOIN LATERAL (
    SELECT (CASE WHEN EXISTS (
      SELECT FROM answers a WHERE a.org_id = i.org_id AND a.inspection_id = i.id AND a.result = 'defect'
    ) THEN 'defects' ELSE 'no_defects' END)::text AS result
  ) r
  CROSS JOIN LATERAL (
    SELECT (CASE
      WHEN count(*) = 0 THEN ''
      WHEN EXISTS (
        SELECT FROM zone_scans z WHERE z.org_id = i.org_id AND z.inspection_id = i.id
          AND NOT EXISTS (SELECT FROM scan_verdicts sv WHERE sv.org_id = z.org_id AND sv.scan_id = z.id)
      ) THEN 'pending'
      ELSE (ARRAY['rejected', 'unverified', 'basic', 'strong'])[min(best.rank)]
    END)::text AS level
    FROM (
      -- The best scan of each zone that needs one. A zone without scans is unverified.
      SELECT coalesce(max(array_position(ARRAY['rejected', 'unverified', 'basic', 'strong'], latest.verdict)), 2) AS rank
      FROM jsonb_array_elements(t.content->'zones') zone
        LEFT JOIN zone_scans z ON z.org_id = i.org_id AND z.inspection_id = i.id AND z.zone_id = (zone->>'id')::uuid
        LEFT JOIN LATERAL (
          SELECT sv.verdict FROM scan_verdicts sv
          WHERE sv.org_id = z.org_id AND sv.scan_id = z.id
          ORDER BY sv.number DESC
          LIMIT 1
        ) latest ON true
      WHERE (zone->>'requires_scan')::boolean
      GROUP BY zone->>'id'
    ) best
  ) l
WHERE i.org_id = @org_id
  AND (sqlc.narg('site_id')::uuid IS NULL OR v.site_id = sqlc.narg('site_id'))
  AND (sqlc.narg('vehicle_id')::uuid IS NULL OR i.vehicle_id = sqlc.narg('vehicle_id'))
  AND (sqlc.narg('driver_id')::uuid IS NULL OR w.driver_id = sqlc.narg('driver_id'))
  AND (sqlc.narg('inspection_type')::text IS NULL OR t.inspection_type = sqlc.narg('inspection_type'))
  AND (sqlc.narg('result')::text IS NULL OR r.result = sqlc.narg('result'))
  AND (sqlc.narg('level')::text IS NULL OR l.level = sqlc.narg('level'))
  AND (NOT @only_late::boolean OR e.late)
  AND (sqlc.narg('from_time')::timestamptz IS NULL OR i.completed_at >= sqlc.narg('from_time'))
  AND (sqlc.narg('to_time')::timestamptz IS NULL OR i.completed_at < sqlc.narg('to_time'))
  AND (sqlc.narg('from_day')::date IS NULL OR coalesce(e.day, (i.completed_at AT TIME ZONE s.time_zone)::date) >= sqlc.narg('from_day'))
  AND (sqlc.narg('to_day')::date IS NULL OR coalesce(e.day, (i.completed_at AT TIME ZONE s.time_zone)::date) <= sqlc.narg('to_day'))
  AND (sqlc.narg('before_time')::timestamptz IS NULL
    OR (i.completed_at, i.id) < (sqlc.narg('before_time'), sqlc.narg('before_id')::uuid))
ORDER BY i.completed_at DESC, i.id DESC
LIMIT @max_rows;

-- name: InspectionTimeZone :one
-- The same as in ListInspectionLog, and whether it comes from an expected inspection. If not, it
-- changes when the vehicle or its site does.
SELECT coalesce(e.time_zone, s.time_zone)::text AS time_zone, (e.time_zone IS NOT NULL)::boolean AS is_expected
FROM inspections i
  JOIN template_versions t ON t.org_id = i.org_id AND t.id = i.template_version_id
  JOIN vehicles v ON v.org_id = i.org_id AND v.id = i.vehicle_id
  JOIN sites s ON s.org_id = v.org_id AND s.id = v.site_id
  LEFT JOIN LATERAL (
    SELECT x.time_zone FROM expected_inspections x
    WHERE x.org_id = i.org_id AND x.vehicle_id = i.vehicle_id AND x.inspection_type = t.inspection_type
      AND x.day BETWEEN (i.completed_at AT TIME ZONE 'UTC')::date - 1 AND (i.completed_at AT TIME ZONE 'UTC')::date + 1
      AND x.day = (i.completed_at AT TIME ZONE x.time_zone)::date
    ORDER BY x.day
    LIMIT 1
  ) e ON true
WHERE i.org_id = @org_id AND i.id = @id;

-- name: ListMissedInspections :many
-- The one with the latest deadline first.
SELECT e.id, e.vehicle_id, v.site_id, e.inspection_type, e.deadline_at, e.time_zone
FROM expected_inspections e JOIN vehicles v ON v.org_id = e.org_id AND v.id = e.vehicle_id
WHERE e.org_id = @org_id AND e.status = 'missed'
  AND (sqlc.narg('site_id')::uuid IS NULL OR v.site_id = sqlc.narg('site_id'))
  AND (sqlc.narg('vehicle_id')::uuid IS NULL OR e.vehicle_id = sqlc.narg('vehicle_id'))
  AND (sqlc.narg('inspection_type')::text IS NULL OR e.inspection_type = sqlc.narg('inspection_type'))
  AND (sqlc.narg('from_day')::date IS NULL OR e.day >= sqlc.narg('from_day'))
  AND (sqlc.narg('to_day')::date IS NULL OR e.day <= sqlc.narg('to_day'))
  AND (sqlc.narg('before_time')::timestamptz IS NULL
    OR (e.deadline_at, e.id) < (sqlc.narg('before_time'), sqlc.narg('before_id')::uuid))
ORDER BY e.deadline_at DESC, e.id DESC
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

-- name: CountUnverifiedZones :many
-- For each active vehicle, the zones that needed a scan in its inspections since a time, and
-- how many of them were unverified. Follows the same rules as verdict.Level, but leaves out
-- zones with a scan that is still pending. Vehicles without such zones are left out.
SELECT i.vehicle_id, count(*) AS zones, count(*) FILTER (WHERE best.rank = 2) AS unverified
FROM vehicles v
  JOIN inspections i ON i.org_id = v.org_id AND i.vehicle_id = v.id
  JOIN template_versions t ON t.org_id = i.org_id AND t.id = i.template_version_id
  CROSS JOIN LATERAL (
    -- The best scan of each zone. A zone without scans is unverified.
    SELECT coalesce(max(array_position(ARRAY['rejected', 'unverified', 'basic', 'strong'], latest.verdict)), 2) AS rank,
      bool_or(z.id IS NOT NULL AND latest.verdict IS NULL) AS is_pending
    FROM jsonb_array_elements(t.content->'zones') zone
      LEFT JOIN zone_scans z ON z.org_id = i.org_id AND z.inspection_id = i.id AND z.zone_id = (zone->>'id')::uuid
      LEFT JOIN LATERAL (
        SELECT sv.verdict FROM scan_verdicts sv
        WHERE sv.org_id = z.org_id AND sv.scan_id = z.id
        ORDER BY sv.number DESC
        LIMIT 1
      ) latest ON true
    WHERE (zone->>'requires_scan')::boolean
    GROUP BY zone->>'id'
  ) best
WHERE v.org_id = @org_id AND v.status = 'active' AND v.id > @after_id AND i.completed_at >= @from_time AND NOT best.is_pending
GROUP BY i.vehicle_id
ORDER BY i.vehicle_id
LIMIT @max_rows;
