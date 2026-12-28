-- SPDX-License-Identifier: AGPL-3.0-or-later

-- +goose Up

-- An Argon2id hash. Null until the user picks a password with a reset link.
ALTER TABLE users ADD COLUMN password_hash text;

-- One row for each browser or phone that is signed in. The API calls these devices.
-- Signing out deletes the row. Tokens are stored only as SHA-256 hashes.
CREATE TABLE sessions (
  id uuid PRIMARY KEY,
  org_id uuid NOT NULL,
  user_id uuid NOT NULL,
  kind text NOT NULL CHECK (kind IN ('browser', 'app')),
  name text NOT NULL,
  created_at timestamptz NOT NULL,
  last_seen_at timestamptz NOT NULL,
  expires_at timestamptz NOT NULL,

  -- The browser's cookie, or the app's access token, which expires before the session.
  token_hash bytea NOT NULL UNIQUE,
  access_expires_at timestamptz,

  -- An app's refresh token has two parts. The first stays the same for the session and
  -- the second changes on every use, so a token whose first part matches but whose
  -- second does not is an old one.
  refresh_family_hash bytea UNIQUE,
  refresh_hash bytea,

  CHECK ((kind = 'app') = (access_expires_at IS NOT NULL)),
  CHECK ((kind = 'app') = (refresh_family_hash IS NOT NULL)),
  CHECK ((kind = 'app') = (refresh_hash IS NOT NULL)),
  FOREIGN KEY (org_id, user_id) REFERENCES users (org_id, id)
);

CREATE INDEX sessions_org_id_user_id_idx ON sessions (org_id, user_id, id);

-- A user has at most one reset link that works.
CREATE TABLE password_resets (
  org_id uuid NOT NULL,
  user_id uuid NOT NULL,
  token_hash bytea NOT NULL UNIQUE,
  expires_at timestamptz NOT NULL,
  PRIMARY KEY (org_id, user_id),
  FOREIGN KEY (org_id, user_id) REFERENCES users (org_id, id)
);

GRANT SELECT, INSERT, UPDATE, DELETE ON sessions, password_resets TO kilroy_app;
