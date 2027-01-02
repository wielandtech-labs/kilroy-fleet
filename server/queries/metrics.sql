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

-- name: MeasureHeldReports :one
-- What phones said they hold and the server does not have. The oldest is now if there is none.
SELECT count(*) FILTER (WHERE refusal IS NULL) AS waiting, count(*) FILTER (WHERE refusal IS NOT NULL) AS refused,
  coalesce(min(signed_at), @now)::timestamptz AS oldest
FROM held_reports;

-- name: CountCrashReports :one
SELECT count(*) FILTER (WHERE source = 'app') AS app, count(*) FILTER (WHERE source = 'dashboard') AS dashboard
FROM crash_reports WHERE received_at > @after;
