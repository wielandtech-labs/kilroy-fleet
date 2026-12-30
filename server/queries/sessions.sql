-- SPDX-License-Identifier: AGPL-3.0-or-later

-- Queries that start from an email address or a token have no org to filter on: they
-- are how a request gets one. Both are unique across the server.

-- name: GetSignIn :one
SELECT id, org_id, active, password_hash FROM users WHERE email = $1;

-- name: InsertSession :execrows
-- Adds nothing if the user was deactivated, may no longer sign in this way, or has another
-- password than the one that was checked. The lock makes a change that is under way finish first.
INSERT INTO sessions (id, org_id, user_id, kind, name, created_at, last_seen_at, expires_at, confirmed_at,
  token_hash, access_expires_at, refresh_family_hash, refresh_hash, method, phone_id)
SELECT @id::uuid, u.org_id, u.id, @kind::text, @name::text, @now::timestamptz, @now::timestamptz, @expires_at::timestamptz, sqlc.narg(confirmed_at)::timestamptz,
  @token_hash::bytea, sqlc.narg(access_expires_at)::timestamptz, sqlc.narg(refresh_family_hash)::bytea, sqlc.narg(refresh_hash)::bytea,
  @method::text, sqlc.narg(phone_id)::uuid
FROM users u
WHERE u.org_id = @org_id AND u.id = @user_id AND u.active AND (@method::text <> 'password' OR u.password_hash = sqlc.narg(password_hash)::text)
  AND sign_in_allowed(u.org_id, u.id, @method::text)
FOR SHARE;

-- name: GetSessionByToken :one
SELECT s.id, s.org_id, s.user_id, s.created_at, s.last_seen_at, s.confirmed_at, s.method,
  ARRAY(SELECT r.role FROM user_roles r WHERE r.org_id = s.org_id AND r.user_id = s.user_id)::text[] AS roles,
  ARRAY(SELECT p.permission FROM user_permissions p WHERE p.org_id = s.org_id AND p.user_id = s.user_id)::text[] AS permissions
FROM sessions s JOIN users u ON u.org_id = s.org_id AND u.id = s.user_id
WHERE s.token_hash = @token_hash AND s.kind = @kind AND u.active AND sign_in_allowed(s.org_id, s.user_id, s.method)
  AND s.expires_at > @now AND (s.access_expires_at IS NULL OR s.access_expires_at > @now);

-- name: TouchSession :exec
UPDATE sessions SET last_seen_at = @now, expires_at = coalesce(sqlc.narg(expires_at), expires_at)
WHERE org_id = @org_id AND id = @id;

-- name: ConfirmSession :execrows
-- Changes nothing if the session has ended or did not begin with a password, or if the password is
-- no longer the one that was checked.
UPDATE sessions s SET confirmed_at = @now::timestamptz FROM users u
WHERE s.org_id = @org_id AND s.id = @id AND u.org_id = s.org_id AND u.id = s.user_id AND u.password_hash = @password_hash::text
  AND s.method = 'password';

-- name: LockSessionByRefreshFamily :one
SELECT s.id, s.org_id, s.user_id, s.refresh_hash, s.method
FROM sessions s JOIN users u ON u.org_id = s.org_id AND u.id = s.user_id
WHERE s.refresh_family_hash = @refresh_family_hash AND s.expires_at > @now AND u.active AND sign_in_allowed(s.org_id, s.user_id, s.method)
FOR UPDATE OF s;

-- name: RotateSession :exec
UPDATE sessions SET last_seen_at = @now, expires_at = @expires_at, token_hash = @token_hash,
  access_expires_at = @access_expires_at::timestamptz, refresh_hash = @refresh_hash
WHERE org_id = @org_id AND id = @id;

-- name: ListSessions :many
SELECT id, kind, name, created_at, last_seen_at FROM sessions
WHERE org_id = @org_id AND user_id = @user_id AND id > @after_id AND expires_at > @now
ORDER BY id
LIMIT @max_rows;

-- name: LockSession :one
SELECT user_id, kind, name FROM sessions WHERE org_id = $1 AND id = $2 FOR UPDATE;

-- name: DeleteSession :exec
DELETE FROM sessions WHERE org_id = $1 AND id = $2;

-- name: DeleteOtherSessions :exec
DELETE FROM sessions WHERE org_id = @org_id AND user_id = @user_id AND id <> @keep_id;

-- name: DeleteSessions :exec
DELETE FROM sessions WHERE org_id = $1 AND user_id = $2;

-- name: DeleteExpiredSessions :exec
DELETE FROM sessions WHERE org_id = @org_id AND user_id = @user_id AND expires_at <= @now;
