-- SPDX-License-Identifier: AGPL-3.0-or-later

-- +goose Up

-- How people in an org can sign in. An org without a row has no provider, requires no work
-- account, and has the default for PINs.
CREATE TABLE sign_in_settings (
  org_id uuid PRIMARY KEY REFERENCES orgs (id),
  issuer text CHECK (issuer <> ''),
  client_id text,
  client_secret text,
  -- Whoever holds one of these roles needs a work account, apart from the emergency admin.
  work_account_roles text[] NOT NULL DEFAULT '{}' CHECK (work_account_roles <@ ARRAY['admin', 'manager', 'mechanic', 'driver']),
  emergency_admin_id uuid,
  pin_offline_days integer NOT NULL DEFAULT 7 CHECK (pin_offline_days BETWEEN 0 AND 30),
  CHECK ((issuer IS NULL) = (client_id IS NULL) AND (issuer IS NULL) = (client_secret IS NULL)),
  CHECK (work_account_roles = '{}' OR issuer IS NOT NULL AND emergency_admin_id IS NOT NULL),
  FOREIGN KEY (org_id, emergency_admin_id) REFERENCES users (org_id, id)
);

-- Which account at the provider belongs to a user. The subject never changes there, unlike an
-- email address, which only links the two at first.
CREATE TABLE work_accounts (
  org_id uuid NOT NULL,
  user_id uuid NOT NULL,
  issuer text NOT NULL,
  subject text NOT NULL,
  linked_at timestamptz NOT NULL,
  PRIMARY KEY (org_id, user_id, issuer),
  UNIQUE (org_id, issuer, subject),
  FOREIGN KEY (org_id, user_id) REFERENCES users (org_id, id)
);

-- Sign-ins with a work account that are under way. A row is deleted when it is used. After the
-- provider's answer, a sign-in for the app gets a second row, with the code for the app.
CREATE TABLE work_account_sign_ins (
  token_hash bytea PRIMARY KEY, -- of the state, or of the code for the app
  org_id uuid NOT NULL REFERENCES orgs (id),
  expires_at timestamptz NOT NULL,
  app_challenge text, -- null for the dashboard

  browser_hash bytea,
  issuer text,
  nonce text,
  verifier text,
  return_to text,
  confirm boolean NOT NULL DEFAULT false,

  user_id uuid,
  CHECK ((user_id IS NULL) = (browser_hash IS NOT NULL)),
  CHECK (user_id IS NULL OR app_challenge IS NOT NULL),
  FOREIGN KEY (org_id, user_id) REFERENCES users (org_id, id)
);

CREATE INDEX work_account_sign_ins_by_expiry ON work_account_sign_ins (expires_at);

-- What a driver types on an enrolled phone. The PIN is an Argon2id hash. A temporary one works
-- until the driver chooses their own with it.
CREATE TABLE driver_pins (
  org_id uuid NOT NULL,
  user_id uuid NOT NULL,
  code text NOT NULL CHECK (code ~ '^[A-Z0-9-]{1,20}$'),
  pin_hash text NOT NULL,
  temporary_until timestamptz,
  PRIMARY KEY (org_id, user_id),
  CONSTRAINT driver_pins_code_key UNIQUE (org_id, code),
  FOREIGN KEY (org_id, user_id) REFERENCES users (org_id, id)
);

-- The phones on which PINs work. Each has a secret, stored only as a SHA-256 hash.
CREATE TABLE enrolled_phones (
  id uuid NOT NULL,
  org_id uuid NOT NULL,
  name text NOT NULL CHECK (name <> ''),
  secret_hash bytea NOT NULL UNIQUE,
  enrolled_by uuid NOT NULL,
  enrolled_at timestamptz NOT NULL,
  PRIMARY KEY (org_id, id),
  FOREIGN KEY (org_id, enrolled_by) REFERENCES users (org_id, id)
);

ALTER TABLE sessions
  ADD COLUMN method text NOT NULL DEFAULT 'password' CHECK (method IN ('password', 'work_account', 'pin')),
  ADD COLUMN phone_id uuid,
  ADD CHECK ((method = 'pin') = (phone_id IS NOT NULL)),
  -- Removing a phone ends the sessions that began with a PIN on it.
  ADD FOREIGN KEY (org_id, phone_id) REFERENCES enrolled_phones (org_id, id) ON DELETE CASCADE;

CREATE INDEX sessions_by_phone ON sessions (org_id, phone_id) WHERE phone_id IS NOT NULL;

-- Whether a user can sign in this way, and stay signed in. Each request asks this, so a change
-- to the settings or to someone's roles counts at once.
-- +goose StatementBegin
CREATE FUNCTION sign_in_allowed(org uuid, person uuid, method text) RETURNS boolean
LANGUAGE sql STABLE AS $$
  SELECT CASE method
    WHEN 'work_account' THEN true
    WHEN 'pin' THEN
      EXISTS (SELECT 1 FROM user_roles WHERE org_id = org AND user_id = person AND role = 'driver')
      AND NOT EXISTS (SELECT 1 FROM sign_in_settings WHERE org_id = org AND 'driver' = ANY (work_account_roles))
    ELSE NOT EXISTS (
      SELECT 1 FROM sign_in_settings s JOIN user_roles r ON r.org_id = s.org_id AND r.role = ANY (s.work_account_roles)
      WHERE s.org_id = org AND r.user_id = person AND s.emergency_admin_id <> person)
  END
$$;
-- +goose StatementEnd

GRANT SELECT, INSERT, UPDATE ON sign_in_settings TO kilroy_app;
GRANT SELECT, INSERT, DELETE ON work_accounts, work_account_sign_ins, enrolled_phones TO kilroy_app;
GRANT UPDATE (name) ON enrolled_phones TO kilroy_app; -- only to lock a row
GRANT SELECT, INSERT, UPDATE, DELETE ON driver_pins TO kilroy_app;
