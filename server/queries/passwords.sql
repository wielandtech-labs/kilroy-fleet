-- SPDX-License-Identifier: AGPL-3.0-or-later

-- name: GetPassword :one
SELECT email, password_hash FROM users WHERE org_id = $1 AND id = $2;

-- name: SetPassword :one
UPDATE users SET password_hash = @password_hash::text WHERE org_id = @org_id AND id = @id AND active RETURNING email;

-- name: ReplacePassword :execrows
-- Changes nothing if the password is no longer the one that was checked.
UPDATE users SET password_hash = @password_hash::text
WHERE org_id = @org_id AND id = @id AND active AND password_hash = @old_hash::text;

-- name: SavePasswordReset :execrows
-- Adds nothing for a user who is deactivated. The lock makes a change to the user that
-- is under way finish first.
INSERT INTO password_resets (org_id, user_id, token_hash, expires_at)
SELECT u.org_id, u.id, @token_hash::bytea, @expires_at::timestamptz FROM users u
WHERE u.org_id = @org_id AND u.id = @user_id AND u.active
FOR SHARE
ON CONFLICT (org_id, user_id) DO UPDATE SET token_hash = excluded.token_hash, expires_at = excluded.expires_at;

-- name: UsePasswordReset :one
DELETE FROM password_resets WHERE token_hash = $1 RETURNING org_id, user_id, expires_at;

-- name: DeletePasswordReset :exec
DELETE FROM password_resets WHERE org_id = $1 AND user_id = $2;
