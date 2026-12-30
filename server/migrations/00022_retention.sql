-- SPDX-License-Identifier: AGPL-3.0-or-later

-- +goose Up

-- How many months the org keeps its inspection records. Null keeps everything. § 396.11(a)(4)
-- asks for three months, and the lowest setting is above that.
ALTER TABLE orgs ADD COLUMN keep_months integer CHECK (keep_months BETWEEN 4 AND 600);

-- Records that must stay whatever the setting is, such as for a lawsuit: those of a vehicle, of a
-- range of days, or of a vehicle in a range of days. A range can be open at either end.
CREATE TABLE legal_holds (
  id uuid NOT NULL,
  org_id uuid NOT NULL REFERENCES orgs (id),
  vehicle_id uuid,
  from_day date,
  to_day date CHECK (to_day >= from_day),
  reason text NOT NULL CHECK (reason <> ''),
  placed_by uuid NOT NULL,
  placed_at timestamptz NOT NULL,
  released_by uuid,
  released_at timestamptz,
  release_reason text CHECK (release_reason <> ''),
  PRIMARY KEY (org_id, id),
  CHECK (num_nonnulls(vehicle_id, from_day, to_day) > 0),
  CHECK ((released_at IS NULL) = (released_by IS NULL)),
  CHECK ((released_at IS NULL) = (release_reason IS NULL)),
  FOREIGN KEY (org_id, vehicle_id) REFERENCES vehicles (org_id, id),
  FOREIGN KEY (org_id, placed_by) REFERENCES users (org_id, id),
  FOREIGN KEY (org_id, released_by) REFERENCES users (org_id, id)
);

REVOKE UPDATE, DELETE, TRUNCATE ON legal_holds FROM kilroy_app, PUBLIC;
GRANT SELECT, INSERT ON legal_holds TO kilroy_app;
GRANT UPDATE (released_by, released_at, release_reason) ON legal_holds TO kilroy_app;

-- The server itself removes records, and nobody else is to blame for that.
ALTER TABLE audit_entries DROP CONSTRAINT audit_entries_actor_kind_check,
  ADD CONSTRAINT audit_entries_actor_kind_check CHECK (actor_kind IN ('user', 'command_line', 'system'));

-- A used read of a tag stays used after its scan is removed. Otherwise it could be sent again.
ALTER TABLE used_counters DROP CONSTRAINT used_counters_org_id_scan_id_fkey;
-- A defect can outlive an inspection that reported it. Its history still names the inspection,
-- because certifications sign the history.
ALTER TABLE defect_events DROP CONSTRAINT defect_events_org_id_inspection_id_fkey;

-- Removing a record looks for everything that refers to it.
CREATE INDEX answers_by_tracked_defect ON answers (org_id, tracked_defect_id) WHERE tracked_defect_id IS NOT NULL;
CREATE INDEX defect_events_by_review ON defect_events (org_id, review_id) WHERE review_id IS NOT NULL;
CREATE INDEX expected_inspections_by_inspection ON expected_inspections (org_id, inspection_id) WHERE inspection_id IS NOT NULL;
CREATE INDEX expected_inspection_changes_by_inspection ON expected_inspection_changes (org_id, inspection_id) WHERE inspection_id IS NOT NULL;
CREATE INDEX report_reviews_by_vehicle ON report_reviews (org_id, vehicle_id);

-- The last day on which a record of a day is kept: the same day of the month, some months later.
-- If that month is too short to have it, this is the first day of the month after, so that the
-- period is never cut short.
CREATE FUNCTION kept_through(day date, months integer) RETURNS date
LANGUAGE sql IMMUTABLE AS $$
  SELECT CASE WHEN extract(day FROM same.day) < extract(day FROM $1) THEN same.day + 1 ELSE same.day END
  FROM (SELECT ($1 + make_interval(months => $2))::date AS day) same
$$;

-- Whether a legal hold covers a record of a vehicle that is about the days from first to last.
CREATE FUNCTION on_legal_hold(org uuid, vehicle uuid, first_day date, last_day date) RETURNS boolean
LANGUAGE sql STABLE AS $$
  SELECT EXISTS (
    SELECT FROM legal_holds h
    WHERE h.org_id = org AND h.released_at IS NULL AND (h.vehicle_id IS NULL OR h.vehicle_id = vehicle)
      AND (h.from_day IS NULL OR h.from_day <= last_day) AND (h.to_day IS NULL OR h.to_day >= first_day)
  )
$$;

-- What can be removed at a moment if records are kept for some months, for one vehicle or, with
-- null, for all. The rules are in docs/CONTRACTS.md, "Retention". This is the only place that has
-- them: both the preview and the removal ask it. Below three months, and without a number, it
-- finds nothing.
CREATE FUNCTION removable_records(org uuid, months integer, moment timestamptz, only_vehicle uuid)
RETURNS TABLE (kind text, id uuid, vehicle_id uuid, day date)
LANGUAGE sql STABLE AS $$
  WITH places AS (
    SELECT v.id, v.status, s.time_zone FROM vehicles v JOIN sites s ON s.org_id = v.org_id AND s.id = v.site_id
    WHERE v.org_id = org AND months >= 3 AND (only_vehicle IS NULL OR v.id = only_vehicle)
  ), old_inspections AS (
    SELECT i.id, i.vehicle_id, d.day, p.status AS vehicle_status
    FROM places p
      JOIN inspections i ON i.org_id = org AND i.vehicle_id = p.id
      JOIN template_versions t ON t.org_id = i.org_id AND t.id = i.template_version_id
      -- The day is the one of ListInspectionLog.
      LEFT JOIN LATERAL (
        SELECT x.time_zone FROM expected_inspections x
        WHERE x.org_id = i.org_id AND x.vehicle_id = i.vehicle_id AND x.inspection_type = t.inspection_type
          AND x.day BETWEEN (i.completed_at AT TIME ZONE 'UTC')::date - 1 AND (i.completed_at AT TIME ZONE 'UTC')::date + 1
          AND x.day = (i.completed_at AT TIME ZONE x.time_zone)::date
        ORDER BY x.day
        LIMIT 1
      ) e ON true
      CROSS JOIN LATERAL (
        SELECT (i.completed_at AT TIME ZONE z.name)::date AS day, (i.received_at AT TIME ZONE z.name)::date AS received,
          (moment AT TIME ZONE z.name)::date AS today
        FROM (SELECT coalesce(e.time_zone, p.time_zone) AS name) z
      ) d
    -- The first condition is only there for the index, and lets a few days too many through.
    WHERE i.completed_at < moment - make_interval(months => months) + interval '4 days'
      -- The phone's clock can have been wrong, so three months must have passed since the
      -- inspection arrived too.
      AND d.today > kept_through(d.day, months) AND d.today > kept_through(d.received, 3)
      AND NOT on_legal_hold(org, i.vehicle_id, d.day, d.day)
  ), settled_defects AS MATERIALIZED (
    -- Certified, and nothing about them is recent.
    SELECT d.id, d.vehicle_id, r.day
    FROM places p
      JOIN defects d ON d.org_id = org AND d.vehicle_id = p.id AND d.status IN ('resolved', 'closed')
      CROSS JOIN LATERAL (SELECT max(c.signed_at) AS at FROM certifications c WHERE c.org_id = d.org_id AND c.defect_id = d.id) certified
      CROSS JOIN LATERAL (SELECT max(e.at) AS at FROM defect_events e WHERE e.org_id = d.org_id AND e.defect_id = d.id) latest
      CROSS JOIN LATERAL (
        SELECT (d.reported_at AT TIME ZONE p.time_zone)::date AS day, (certified.at AT TIME ZONE p.time_zone)::date AS certified,
          (latest.at AT TIME ZONE p.time_zone)::date AS latest, (moment AT TIME ZONE p.time_zone)::date AS today
      ) r
    WHERE r.today > kept_through(r.day, months) AND r.today > kept_through(r.certified, months)
      AND NOT on_legal_hold(org, d.vehicle_id, r.day, greatest(r.day, r.latest))
  ), free_inspections AS MATERIALIZED (
    -- Nobody still works on something that they reported.
    SELECT o.id, o.vehicle_id, o.day FROM old_inspections o
    WHERE NOT EXISTS (
        SELECT FROM answers a WHERE a.org_id = org AND a.inspection_id = o.id AND a.tracked_defect_id IS NOT NULL
          AND NOT EXISTS (SELECT FROM settled_defects s WHERE s.id = a.tracked_defect_id)
      ) AND NOT EXISTS (
        SELECT FROM zone_scans z
          JOIN tag_reports r ON r.org_id = z.org_id AND r.scan_id = z.id
          JOIN tag_repair_tasks k ON k.org_id = r.org_id AND k.id = r.task_id
        WHERE z.org_id = org AND z.inspection_id = o.id AND k.closed_at IS NULL AND o.vehicle_status = 'active'
      )
  ), row_inspections AS MATERIALIZED (
    -- The inspections that rows of expected inspections name, now or in their history.
    SELECT e.id AS row_id, e.inspection_id FROM places p
      JOIN expected_inspections e ON e.org_id = org AND e.vehicle_id = p.id AND e.inspection_id IS NOT NULL
    UNION
    SELECT e.id, c.inspection_id FROM places p
      JOIN expected_inspections e ON e.org_id = org AND e.vehicle_id = p.id
      JOIN expected_inspection_changes c ON c.org_id = e.org_id AND c.expected_inspection_id = e.id AND c.inspection_id IS NOT NULL
  ), gone_rows AS MATERIALIZED (
    SELECT e.id, e.vehicle_id, e.day FROM places p
      JOIN expected_inspections e ON e.org_id = org AND e.vehicle_id = p.id
    WHERE (moment AT TIME ZONE e.time_zone)::date > kept_through(e.day, months)
      AND NOT on_legal_hold(org, e.vehicle_id, e.day, e.day)
      AND NOT EXISTS (
        SELECT FROM row_inspections r WHERE r.row_id = e.id AND NOT EXISTS (SELECT FROM free_inspections f WHERE f.id = r.inspection_id)
      )
  ), gone_inspections AS MATERIALIZED (
    SELECT f.id, f.vehicle_id, f.day FROM free_inspections f
    WHERE NOT EXISTS (
      SELECT FROM row_inspections r WHERE r.inspection_id = f.id AND NOT EXISTS (SELECT FROM gone_rows g WHERE g.id = r.row_id)
    )
  ), gone_defects AS MATERIALIZED (
    SELECT s.id, s.vehicle_id, s.day FROM settled_defects s
    WHERE NOT EXISTS (
      SELECT FROM answers a WHERE a.org_id = org AND a.tracked_defect_id = s.id
        AND NOT EXISTS (SELECT FROM gone_inspections g WHERE g.id = a.inspection_id)
    )
  ), gone_reviews AS (
    SELECT r.id, r.vehicle_id, d.day FROM places p
      JOIN report_reviews r ON r.org_id = org AND r.vehicle_id = p.id
      CROSS JOIN LATERAL (
        SELECT (r.reviewed_at AT TIME ZONE p.time_zone)::date AS day, (r.received_at AT TIME ZONE p.time_zone)::date AS received,
          (moment AT TIME ZONE p.time_zone)::date AS today
      ) d
    WHERE d.today > kept_through(d.day, months) AND d.today > kept_through(d.received, 3)
      AND NOT on_legal_hold(org, r.vehicle_id, d.day, d.day)
      AND NOT EXISTS (
        SELECT FROM inspections i WHERE i.org_id = org AND i.id = r.report_id
          AND NOT EXISTS (SELECT FROM gone_inspections g WHERE g.id = i.id)
      ) AND NOT EXISTS (
        SELECT FROM defect_events e WHERE e.org_id = org AND e.review_id = r.id
          AND NOT EXISTS (SELECT FROM gone_defects g WHERE g.id = e.defect_id)
      )
  )
  SELECT 'inspection', g.id, g.vehicle_id, g.day FROM gone_inspections g
  UNION ALL
  SELECT 'defect', g.id, g.vehicle_id, g.day FROM gone_defects g
  UNION ALL
  SELECT 'report_review', g.id, g.vehicle_id, g.day FROM gone_reviews g
  UNION ALL
  SELECT 'expected_inspection', g.id, g.vehicle_id, g.day FROM gone_rows g
$$;

-- Removes what removable_records finds for a vehicle, and returns how much that was and which
-- photos it named. The server's role cannot delete these records in any other way. This runs with
-- the rights of the owner, so it takes neither IDs of records nor a number of months. The caller
-- holds the lock on the org.
-- +goose StatementBegin
CREATE FUNCTION remove_expired_records(org uuid, vehicle uuid, moment timestamptz)
RETURNS TABLE (inspection_count integer, defect_count integer, review_count integer, expected_count integer, named_photos uuid[])
LANGUAGE plpgsql SECURITY DEFINER
SET search_path = public, pg_temp
SET plan_cache_mode = force_custom_plan
AS $$
DECLARE
  period integer := (SELECT o.keep_months FROM orgs o WHERE o.id = org);
  old_inspections uuid[];
  old_defects uuid[];
  old_reviews uuid[];
  old_rows uuid[];
  old_scans uuid[];
  old_walkarounds uuid[];
  old_tasks uuid[];
BEGIN
  SELECT coalesce(array_agg(r.id) FILTER (WHERE r.kind = 'inspection'), '{}'), coalesce(array_agg(r.id) FILTER (WHERE r.kind = 'defect'), '{}'),
    coalesce(array_agg(r.id) FILTER (WHERE r.kind = 'report_review'), '{}'), coalesce(array_agg(r.id) FILTER (WHERE r.kind = 'expected_inspection'), '{}')
  INTO old_inspections, old_defects, old_reviews, old_rows
  FROM removable_records(org, period, moment, vehicle) r;

  old_scans := ARRAY(SELECT s.id FROM zone_scans s WHERE s.org_id = org AND s.inspection_id = ANY (old_inspections));
  old_walkarounds := ARRAY(SELECT DISTINCT i.walkaround_id FROM inspections i WHERE i.org_id = org AND i.id = ANY (old_inspections));
  old_tasks := ARRAY(SELECT DISTINCT r.task_id FROM tag_reports r WHERE r.org_id = org AND r.scan_id = ANY (old_scans));
  named_photos := ARRAY(
    SELECT unnest(s.photo_ids) FROM zone_scans s WHERE s.org_id = org AND s.id = ANY (old_scans)
    UNION
    SELECT unnest(a.defect_photo_ids) FROM answers a WHERE a.org_id = org AND a.inspection_id = ANY (old_inspections)
    UNION
    SELECT unnest(e.photo_ids) FROM defect_events e WHERE e.org_id = org AND e.defect_id = ANY (old_defects)
  );

  -- The history of these rows goes with them.
  DELETE FROM expected_inspections e WHERE e.org_id = org AND e.id = ANY (old_rows);

  DELETE FROM tag_reports r WHERE r.org_id = org AND r.scan_id = ANY (old_scans);
  DELETE FROM tag_repair_tasks k WHERE k.org_id = org AND k.id = ANY (old_tasks)
    AND NOT EXISTS (SELECT FROM tag_reports r WHERE r.org_id = k.org_id AND r.task_id = k.id);
  DELETE FROM scan_verdicts v WHERE v.org_id = org AND v.scan_id = ANY (old_scans);
  DELETE FROM zone_scans s WHERE s.org_id = org AND s.id = ANY (old_scans);
  DELETE FROM answers a WHERE a.org_id = org AND a.inspection_id = ANY (old_inspections);
  DELETE FROM signatures s WHERE s.org_id = org AND s.inspection_id = ANY (old_inspections);
  DELETE FROM amendments a WHERE a.org_id = org AND a.inspection_id = ANY (old_inspections);
  DELETE FROM inspections i WHERE i.org_id = org AND i.id = ANY (old_inspections);
  DELETE FROM walkarounds w WHERE w.org_id = org AND w.id = ANY (old_walkarounds)
    AND NOT EXISTS (SELECT FROM inspections i WHERE i.org_id = w.org_id AND i.walkaround_id = w.id);

  DELETE FROM defect_events e WHERE e.org_id = org AND e.defect_id = ANY (old_defects);
  DELETE FROM certifications c WHERE c.org_id = org AND c.defect_id = ANY (old_defects);
  DELETE FROM defects d WHERE d.org_id = org AND d.id = ANY (old_defects);

  DELETE FROM report_review_defects d WHERE d.org_id = org AND d.review_id = ANY (old_reviews);
  DELETE FROM report_reviews r WHERE r.org_id = org AND r.id = ANY (old_reviews);

  -- Phones keep the last report and the certified defects as part of the vehicle.
  IF cardinality(old_inspections) + cardinality(old_defects) > 0 THEN
    PERFORM note_sync_change(org, 'vehicle', vehicle);
  END IF;
  inspection_count := cardinality(old_inspections);
  defect_count := cardinality(old_defects);
  review_count := cardinality(old_reviews);
  expected_count := cardinality(old_rows);
  RETURN NEXT;
END
$$;
-- +goose StatementEnd

REVOKE EXECUTE ON FUNCTION remove_expired_records(uuid, uuid, timestamptz) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION remove_expired_records(uuid, uuid, timestamptz) TO kilroy_app;
