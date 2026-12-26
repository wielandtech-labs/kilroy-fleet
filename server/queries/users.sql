-- SPDX-License-Identifier: AGPL-3.0-or-later

-- name: ListUsers :many
SELECT u.id, u.name, u.email, u.active,
  ARRAY(SELECT r.role FROM user_roles r WHERE r.org_id = u.org_id AND r.user_id = u.id ORDER BY r.role)::text[] AS roles,
  ARRAY(SELECT p.permission FROM user_permissions p WHERE p.org_id = u.org_id AND p.user_id = u.id ORDER BY p.permission)::text[] AS permissions
FROM users u
WHERE u.org_id = @org_id AND u.id > @after_id
ORDER BY u.id
LIMIT @max_rows;

-- name: GetUser :one
SELECT u.id, u.name, u.email, u.active,
  ARRAY(SELECT r.role FROM user_roles r WHERE r.org_id = u.org_id AND r.user_id = u.id ORDER BY r.role)::text[] AS roles,
  ARRAY(SELECT p.permission FROM user_permissions p WHERE p.org_id = u.org_id AND p.user_id = u.id ORDER BY p.permission)::text[] AS permissions
FROM users u
WHERE u.org_id = @org_id AND u.id = @id;

-- name: InsertUser :exec
INSERT INTO users (id, org_id, name, email, created_at) VALUES ($1, $2, $3, $4, $5);

-- name: UpdateUser :exec
UPDATE users SET name = @name, email = @email, active = @active WHERE org_id = @org_id AND id = @id;

-- name: DeleteUserRoles :exec
DELETE FROM user_roles WHERE org_id = $1 AND user_id = $2;

-- name: InsertUserRoles :exec
INSERT INTO user_roles (org_id, user_id, role) SELECT @org_id, @user_id, unnest(@roles::text[]);

-- name: DeleteUserPermissions :exec
DELETE FROM user_permissions WHERE org_id = $1 AND user_id = $2;

-- name: InsertUserPermissions :exec
INSERT INTO user_permissions (org_id, user_id, permission) SELECT @org_id, @user_id, unnest(@permissions::text[]);

-- name: HasActiveAdmin :one
SELECT EXISTS (
  SELECT FROM users u JOIN user_roles r ON r.org_id = u.org_id AND r.user_id = u.id
  WHERE u.org_id = $1 AND u.active AND r.role = 'admin'
);
