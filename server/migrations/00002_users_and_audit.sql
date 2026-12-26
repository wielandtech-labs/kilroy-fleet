-- SPDX-License-Identifier: AGPL-3.0-or-later

-- +goose Up

-- The server works as this role, whichever user it connects as. Each migration that
-- adds a table grants the role only what the server needs there. Roles belong to the
-- whole Postgres cluster, so another database may have created it already.
-- +goose StatementBegin
DO $$
BEGIN
  CREATE ROLE kilroy_app NOLOGIN;
  IF NOT (SELECT rolsuper FROM pg_roles WHERE rolname = current_user) THEN
    GRANT kilroy_app TO CURRENT_USER;
  END IF;
EXCEPTION WHEN duplicate_object OR unique_violation THEN
  NULL;
END
$$;
-- +goose StatementEnd

CREATE TABLE orgs (
  id uuid PRIMARY KEY,
  name text NOT NULL CHECK (name <> ''),
  created_at timestamptz NOT NULL
);

CREATE TABLE users (
  id uuid PRIMARY KEY,
  org_id uuid NOT NULL REFERENCES orgs (id),
  name text NOT NULL CHECK (name <> ''),
  -- Unique across orgs, because signing in starts from the address alone.
  email text NOT NULL CONSTRAINT users_email_key UNIQUE CHECK (email = lower(email)),
  active boolean NOT NULL DEFAULT true,
  created_at timestamptz NOT NULL,
  UNIQUE (org_id, id)
);

CREATE TABLE user_roles (
  org_id uuid NOT NULL,
  user_id uuid NOT NULL,
  role text NOT NULL CHECK (role IN ('admin', 'manager', 'mechanic', 'driver')),
  PRIMARY KEY (org_id, user_id, role),
  FOREIGN KEY (org_id, user_id) REFERENCES users (org_id, id)
);

CREATE TABLE user_permissions (
  org_id uuid NOT NULL,
  user_id uuid NOT NULL,
  permission text NOT NULL CHECK (permission IN ('certify_repairs')),
  PRIMARY KEY (org_id, user_id, permission),
  FOREIGN KEY (org_id, user_id) REFERENCES users (org_id, id)
);

CREATE TABLE audit_entries (
  id uuid PRIMARY KEY,
  org_id uuid NOT NULL REFERENCES orgs (id),
  at timestamptz NOT NULL,
  -- command_line is someone with access to the server itself, who has no user ID.
  actor_kind text NOT NULL CHECK (actor_kind IN ('user', 'command_line')),
  actor_id uuid,
  action text NOT NULL,
  target_kind text NOT NULL,
  target_id uuid NOT NULL,
  before jsonb,
  after jsonb,
  CHECK ((actor_kind = 'user') = (actor_id IS NOT NULL)),
  FOREIGN KEY (org_id, actor_id) REFERENCES users (org_id, id)
);

CREATE INDEX audit_entries_org_id_at_idx ON audit_entries (org_id, at);

GRANT SELECT ON goose_db_version TO kilroy_app;
GRANT SELECT, INSERT, UPDATE, DELETE ON river_job, river_leader, river_queue, river_notification TO kilroy_app;
GRANT USAGE ON SEQUENCE river_job_id_seq, river_notification_id_seq TO kilroy_app;
GRANT SELECT, INSERT, UPDATE ON orgs, users TO kilroy_app;
GRANT SELECT, INSERT, DELETE ON user_roles, user_permissions TO kilroy_app;
GRANT SELECT, INSERT ON audit_entries TO kilroy_app;

-- Audit entries are append-only. The role was never granted these; revoking them
-- also undoes any default privileges that the database's owner set up.
REVOKE UPDATE, DELETE, TRUNCATE ON audit_entries FROM kilroy_app, PUBLIC;
