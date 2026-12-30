-- SPDX-License-Identifier: AGPL-3.0-or-later

-- name: ListStoredPhotos :many
-- The photos whose content is in the storage.
SELECT org_id, object_id, stored_sha256 FROM photos WHERE stored_at IS NOT NULL ORDER BY org_id, object_id;

-- name: IsPhotoStored :one
SELECT EXISTS (SELECT FROM photos WHERE org_id = @org_id AND object_id = @object_id AND stored_at IS NOT NULL);

-- name: CountSecureTags :many
-- How many tags in use each master key belongs to.
SELECT key_version::smallint AS key_version, count(*) AS tags FROM tags
WHERE key_version IS NOT NULL AND status <> 'retired'
GROUP BY key_version ORDER BY key_version;
