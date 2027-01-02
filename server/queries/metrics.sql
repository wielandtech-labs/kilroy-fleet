-- SPDX-License-Identifier: AGPL-3.0-or-later

-- name: CountWaitingJobs :many
-- The jobs that are not finished, and those that failed for good. The oldest is the one that
-- could have started longest ago, or the start of 1970 if none is ready to start.
SELECT queue, state::text AS state, count(*) AS jobs,
  coalesce(min(scheduled_at) FILTER (WHERE state = 'available'), 'epoch')::timestamptz AS oldest
FROM river_job WHERE state IN ('available', 'pending', 'running', 'retryable', 'scheduled', 'discarded')
GROUP BY queue, state ORDER BY queue, state;

-- name: CountOverdueExpectations :one
-- Expected inspections that the job for missed ones should have dealt with.
SELECT count(*) FROM expected_inspections WHERE status = 'due' AND grace_ends_at <= @now;

-- name: ListFailedJobKinds :many
-- When a job of each kind last failed for good. River forgets these jobs after a week.
SELECT kind, max(finalized_at)::timestamptz AS failed_at FROM river_job
WHERE state = 'discarded' AND finalized_at IS NOT NULL GROUP BY kind ORDER BY kind;

-- name: GetLastSavedBackup :one
-- The start of 1970 if none was saved since the given time, which keeps this from reading the
-- whole audit log. Each backup is in the log of every org that there was at the time.
SELECT coalesce(max(last.at), 'epoch')::timestamptz AS saved_at FROM orgs o
CROSS JOIN LATERAL (
  SELECT e.at FROM audit_entries e WHERE e.org_id = o.id AND e.action = 'backup.saved' AND e.at >= @since ORDER BY e.at DESC LIMIT 1
) last;
