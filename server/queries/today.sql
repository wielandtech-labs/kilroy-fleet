-- SPDX-License-Identifier: AGPL-3.0-or-later

-- name: TodayAtSites :one
-- The days that it is now at one site, or at all sites with active vehicles. It is the day in
-- UTC if there are none.
SELECT coalesce(min(d.day), (@now::timestamptz AT TIME ZONE 'UTC')::date)::date AS from_day,
  coalesce(max(d.day), (@now AT TIME ZONE 'UTC')::date)::date AS to_day
FROM sites s CROSS JOIN LATERAL (SELECT (@now AT TIME ZONE s.time_zone)::date AS day) d
WHERE s.org_id = @org_id
  AND CASE WHEN sqlc.narg('site_id')::uuid IS NULL
    THEN EXISTS (SELECT FROM vehicles v WHERE v.org_id = s.org_id AND v.site_id = s.id AND v.status = 'active')
    ELSE s.id = sqlc.narg('site_id') END;

-- name: CountDoNotOperate :one
SELECT count(*) FROM vehicles v
WHERE v.org_id = @org_id AND v.status = 'active' AND vehicle_status(v.org_id, v.id) = 'do_not_operate'
  AND (sqlc.narg('site_id')::uuid IS NULL OR v.site_id = sqlc.narg('site_id'));

-- name: CountPendingSafetyDefects :one
-- Those of retired vehicles count too, as in ListDefects.
SELECT count(*) FROM defects d JOIN vehicles v ON v.org_id = d.org_id AND v.id = d.vehicle_id
WHERE d.org_id = @org_id AND d.severity = 'safety' AND d.status IN ('open', 'in_progress', 'waiting_parts')
  AND (sqlc.narg('site_id')::uuid IS NULL OR v.site_id = sqlc.narg('site_id'));
