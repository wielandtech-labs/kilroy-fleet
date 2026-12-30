-- SPDX-License-Identifier: AGPL-3.0-or-later

-- name: SignInAllowed :one
SELECT sign_in_allowed(@org_id::uuid, @user_id::uuid, @method::text)::boolean AS allowed;

-- name: GetSignInSettings :one
SELECT issuer, client_id, client_secret, work_account_roles, emergency_admin_id, pin_offline_days
FROM sign_in_settings WHERE org_id = $1;

-- name: SaveSignInSettings :exec
INSERT INTO sign_in_settings (org_id, issuer, client_id, client_secret, work_account_roles, emergency_admin_id, pin_offline_days)
VALUES ($1, $2, $3, $4, $5, $6, $7)
ON CONFLICT (org_id) DO UPDATE SET issuer = excluded.issuer, client_id = excluded.client_id, client_secret = excluded.client_secret,
  work_account_roles = excluded.work_account_roles, emergency_admin_id = excluded.emergency_admin_id, pin_offline_days = excluded.pin_offline_days;

-- name: FirstOrgProvider :one
-- The provider of the org that the server describes to people who are not signed in.
SELECT s.org_id, s.issuer, s.client_id, s.client_secret FROM sign_in_settings s
WHERE s.org_id = (SELECT id FROM orgs ORDER BY created_at, id LIMIT 1) AND s.issuer IS NOT NULL;

-- name: IsEmergencyAdmin :one
SELECT EXISTS (SELECT 1 FROM sign_in_settings WHERE org_id = @org_id AND emergency_admin_id = @user_id::uuid);

-- name: CanBeEmergencyAdmin :one
SELECT EXISTS (
  SELECT 1 FROM users u JOIN user_roles r ON r.org_id = u.org_id AND r.user_id = u.id
  WHERE u.org_id = @org_id AND u.id = @user_id AND u.active AND u.password_hash IS NOT NULL AND r.role = 'admin'
);

-- name: GetUserSignIn :one
SELECT p.code, p.temporary_until, EXISTS (
  SELECT 1 FROM work_accounts w JOIN sign_in_settings s ON s.org_id = w.org_id AND s.issuer = w.issuer
  WHERE w.org_id = u.org_id AND w.user_id = u.id) AS work_account
FROM users u LEFT JOIN driver_pins p ON p.org_id = u.org_id AND p.user_id = u.id
WHERE u.org_id = @org_id AND u.id = @user_id;

-- name: InsertWorkAccountSignIn :exec
INSERT INTO work_account_sign_ins (token_hash, org_id, expires_at, app_challenge, browser_hash, issuer, nonce, verifier, return_to, confirm)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10);

-- name: InsertAppCode :exec
INSERT INTO work_account_sign_ins (token_hash, org_id, expires_at, app_challenge, user_id)
VALUES (@token_hash, @org_id, @expires_at, @app_challenge::text, @user_id::uuid);

-- name: UseWorkAccountSignIn :one
-- Finds the org too, because the browser that comes back is not signed in.
DELETE FROM work_account_sign_ins WHERE token_hash = @token_hash AND user_id IS NULL
RETURNING *;

-- name: UseAppCode :one
DELETE FROM work_account_sign_ins WHERE token_hash = @token_hash AND user_id IS NOT NULL
RETURNING org_id, user_id, app_challenge, expires_at;

-- name: DeleteExpiredWorkAccountSignIns :exec
DELETE FROM work_account_sign_ins WHERE expires_at <= @now;

-- name: GetWorkAccountUser :one
SELECT u.id, u.active FROM work_accounts w JOIN users u ON u.org_id = w.org_id AND u.id = w.user_id
WHERE w.org_id = @org_id AND w.issuer = @issuer AND w.subject = @subject;

-- name: LinkWorkAccount :one
-- Links nothing if the user is deactivated or has another work account of this provider. The
-- lock makes a change of the email address that is under way finish first.
WITH person AS (
  SELECT u.org_id, u.id FROM users u WHERE u.org_id = @org_id AND u.email = @email AND u.active FOR SHARE
)
INSERT INTO work_accounts (org_id, user_id, issuer, subject, linked_at)
SELECT person.org_id, person.id, @issuer::text, @subject::text, @linked_at::timestamptz FROM person
ON CONFLICT DO NOTHING
RETURNING user_id;

-- name: DeleteWorkAccounts :execrows
DELETE FROM work_accounts WHERE org_id = $1 AND user_id = $2;

-- name: SavePIN :exec
INSERT INTO driver_pins (org_id, user_id, code, pin_hash, temporary_until)
VALUES (@org_id, @user_id, @code, @pin_hash, @temporary_until::timestamptz)
ON CONFLICT (org_id, user_id) DO UPDATE SET code = excluded.code, pin_hash = excluded.pin_hash, temporary_until = excluded.temporary_until;

-- name: ChoosePIN :execrows
-- Changes nothing if the PIN is no longer the one that was checked.
UPDATE driver_pins SET pin_hash = @pin_hash, temporary_until = NULL
WHERE org_id = @org_id AND user_id = @user_id AND pin_hash = @old_hash::text;

-- name: DeletePIN :execrows
DELETE FROM driver_pins WHERE org_id = $1 AND user_id = $2;

-- name: DeleteTemporaryPIN :exec
DELETE FROM driver_pins WHERE org_id = $1 AND user_id = $2 AND temporary_until IS NOT NULL;

-- name: GetPIN :one
SELECT p.user_id, p.pin_hash, p.temporary_until FROM driver_pins p JOIN users u ON u.org_id = p.org_id AND u.id = p.user_id
WHERE p.org_id = @org_id AND p.code = @code AND u.active;

-- name: LockPIN :one
-- Keeps the PIN from being replaced until the session that it allows is saved.
SELECT pin_hash FROM driver_pins WHERE org_id = $1 AND user_id = $2 FOR SHARE;

-- name: InsertPhone :exec
INSERT INTO enrolled_phones (id, org_id, name, secret_hash, enrolled_by, enrolled_at) VALUES ($1, $2, $3, $4, $5, $6);

-- name: ListPhones :many
SELECT id, name, enrolled_by, enrolled_at FROM enrolled_phones
WHERE org_id = @org_id AND id > @after_id
ORDER BY id
LIMIT @max_rows;

-- name: GetPhoneBySecret :one
-- Finds the org too, because nobody is signed in yet.
SELECT id, org_id, name FROM enrolled_phones WHERE secret_hash = $1;

-- name: LockPhone :execrows
SELECT id FROM enrolled_phones WHERE org_id = $1 AND id = $2 FOR KEY SHARE;

-- name: DeletePhone :one
DELETE FROM enrolled_phones WHERE org_id = $1 AND id = $2 RETURNING name;

-- name: DeleteSessionsByMethod :exec
DELETE FROM sessions WHERE org_id = @org_id AND user_id = @user_id AND method = @method;

-- name: DeletePhoneSessions :exec
-- Ends a driver's earlier sessions on a phone.
DELETE FROM sessions WHERE org_id = @org_id AND user_id = @user_id AND phone_id = @phone_id::uuid;
