-- SPDX-License-Identifier: AGPL-3.0-or-later

-- name: LockOrgs :exec
-- Makes other transactions that would add the first org wait for this one.
LOCK TABLE orgs IN SHARE ROW EXCLUSIVE MODE;

-- name: OrgExists :one
SELECT EXISTS (SELECT FROM orgs);

-- name: InsertOrg :exec
INSERT INTO orgs (id, name, created_at) VALUES ($1, $2, $3);

-- name: ListOrgIDs :many
SELECT id FROM orgs ORDER BY id;

-- name: FirstOrgName :one
-- Empty until there is an org.
SELECT coalesce((SELECT name FROM orgs ORDER BY created_at, id LIMIT 1), '')::text AS name;

-- name: TryLockOrg :execrows
-- Takes the lock of LockOrg if it is free, and otherwise finds no row.
SELECT id FROM orgs WHERE id = $1 FOR NO KEY UPDATE SKIP LOCKED;

-- name: LockOrg :exec
-- Makes changes to one org's users or fleet happen one at a time.
SELECT id FROM orgs WHERE id = $1 FOR NO KEY UPDATE;
