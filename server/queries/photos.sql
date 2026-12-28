-- SPDX-License-Identifier: AGPL-3.0-or-later

-- name: ClaimPhoto :one
-- Adds a photo, or notes that the same one was sent again. Finds no row if the ID belongs to
-- another photo.
INSERT INTO photos (id, org_id, object_id, uploader_id, received_sha256, stored_sha256, first_sent_at, last_sent_at)
VALUES (@id, @org_id, @object_id, @uploader_id, @received_sha256, @stored_sha256, @now, @now)
ON CONFLICT (org_id, id) DO UPDATE SET last_sent_at = greatest(photos.last_sent_at, excluded.last_sent_at)
  WHERE photos.received_sha256 = excluded.received_sha256
RETURNING object_id, stored_sha256, stored_at;

-- name: FinishPhoto :exec
-- The hash can differ from the one in ClaimPhoto, if a newer server removes more metadata.
UPDATE photos SET stored_sha256 = @stored_sha256, stored_at = @now WHERE org_id = @org_id AND id = @id;

-- name: GetPhoto :one
SELECT object_id, stored_sha256 FROM photos WHERE org_id = @org_id AND id = @id AND stored_at IS NOT NULL;

-- name: ListUnusedPhotos :many
-- A photo is in use if any record names it. Every column that holds photo IDs must be here,
-- which a test checks.
SELECT p.id FROM photos p
WHERE p.org_id = @org_id AND p.last_sent_at < @before
  AND (sqlc.narg(ids)::uuid[] IS NULL OR p.id = ANY (sqlc.narg(ids)::uuid[]))
  AND NOT EXISTS (SELECT FROM zone_scans r WHERE r.org_id = p.org_id AND r.photo_ids @> ARRAY[p.id])
  AND NOT EXISTS (SELECT FROM answers r WHERE r.org_id = p.org_id AND r.defect_photo_ids @> ARRAY[p.id])
  AND NOT EXISTS (SELECT FROM defect_events r WHERE r.org_id = p.org_id AND r.photo_ids @> ARRAY[p.id])
ORDER BY p.id;

-- name: RemovePhotos :execrows
-- Remembers the content of each, so that it is deleted from the storage even after a restart.
WITH gone AS (
  DELETE FROM photos p WHERE p.org_id = @org_id AND p.id = ANY (@ids::uuid[])
    AND p.last_sent_at < @before -- it can be sent again at any moment
  RETURNING p.org_id, p.object_id
)
INSERT INTO removed_photos (object_id, org_id, removed_at) SELECT gone.object_id, gone.org_id, @now FROM gone;

-- name: ListRemovedPhotos :many
SELECT object_id FROM removed_photos WHERE org_id = @org_id ORDER BY object_id;

-- name: ForgetRemovedPhoto :exec
DELETE FROM removed_photos WHERE org_id = @org_id AND object_id = @object_id;
