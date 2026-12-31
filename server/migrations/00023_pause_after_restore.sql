-- SPDX-License-Identifier: AGPL-3.0-or-later

-- +goose Up

-- When the backup was made that the org was restored from. Until an admin has confirmed the
-- retention setting and the legal holds, no records are removed, because changes to these after
-- the backup are lost. Null if there is nothing to confirm.
ALTER TABLE orgs ADD COLUMN restored_backup_at timestamptz;

-- A restore under an earlier version, or of a backup from one, has only left an audit entry.
UPDATE orgs o SET restored_backup_at = (
  SELECT min((e.after ->> 'backup_created_at')::timestamptz) FROM audit_entries e WHERE e.org_id = o.id AND e.action = 'backup.restored'
);

-- Removes what removable_records finds for a vehicle, and returns how much that was and which
-- photos it named. The server's role cannot delete these records in any other way. This runs with
-- the rights of the owner, so it takes neither IDs of records nor a number of months. The caller
-- holds the lock on the org. Compared with 00022, it finds nothing while removal is paused.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION remove_expired_records(org uuid, vehicle uuid, moment timestamptz)
RETURNS TABLE (inspection_count integer, defect_count integer, review_count integer, expected_count integer, named_photos uuid[])
LANGUAGE plpgsql SECURITY DEFINER
SET search_path = public, pg_temp
SET plan_cache_mode = force_custom_plan
AS $$
DECLARE
  -- Without a number, removable_records finds nothing.
  period integer := (SELECT CASE WHEN o.restored_backup_at IS NULL THEN o.keep_months END FROM orgs o WHERE o.id = org);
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
