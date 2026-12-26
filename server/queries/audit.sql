-- SPDX-License-Identifier: AGPL-3.0-or-later

-- name: InsertAuditEntry :exec
INSERT INTO audit_entries (id, org_id, at, actor_kind, actor_id, action, target_kind, target_id, before, after)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10);
