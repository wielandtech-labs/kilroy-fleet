-- SPDX-License-Identifier: AGPL-3.0-or-later

-- +goose Up

-- What each phone with the driver app last said about itself. An enrolled phone, on which PINs work,
-- is something else: this has every phone whose app has reported.
CREATE TABLE phones (
  id uuid NOT NULL, -- which the app made up
  org_id uuid NOT NULL REFERENCES orgs (id),
  name text NOT NULL,
  app_version text NOT NULL,
  platform text NOT NULL,
  reported_by uuid NOT NULL,
  reported_at timestamptz NOT NULL,
  PRIMARY KEY (org_id, id),
  FOREIGN KEY (org_id, reported_by) REFERENCES users (org_id, id)
);

-- The signed inspections and reviews that a phone said it holds. They are not on the server yet, or
-- not completely, so nothing refers to them.
CREATE TABLE phone_unsent (
  org_id uuid NOT NULL,
  phone_id uuid NOT NULL,
  report_id uuid NOT NULL,
  kind text NOT NULL CHECK (kind IN ('inspection', 'review')),
  driver_id uuid NOT NULL,
  unit_number text NOT NULL,
  signed_at timestamptz NOT NULL, -- corrected for the phone's clock
  photo_ids uuid[] NOT NULL,
  refusal text CHECK (refusal <> ''),
  PRIMARY KEY (org_id, phone_id, report_id),
  FOREIGN KEY (org_id, phone_id) REFERENCES phones (org_id, id) ON DELETE CASCADE,
  FOREIGN KEY (org_id, driver_id) REFERENCES users (org_id, id)
);

-- Those that the server still does not have. A phone can lose its connection, or be closed, right
-- after it sent something, and then it cannot say so.
CREATE VIEW held_reports AS
SELECT u.* FROM phone_unsent u
WHERE NOT CASE u.kind
    WHEN 'inspection' THEN EXISTS (SELECT FROM inspections i WHERE i.org_id = u.org_id AND i.id = u.report_id)
    ELSE EXISTS (SELECT FROM report_reviews r WHERE r.org_id = u.org_id AND r.id = u.report_id)
  END
  OR EXISTS (
    SELECT FROM unnest(u.photo_ids) AS named (id)
    WHERE NOT EXISTS (SELECT FROM photos p WHERE p.org_id = u.org_id AND p.id = named.id AND p.stored_at IS NOT NULL)
  );

-- Crashes of the driver app and the dashboard, without what looks like a secret.
CREATE TABLE crash_reports (
  id uuid NOT NULL, -- which the app or the dashboard made up
  org_id uuid NOT NULL REFERENCES orgs (id),
  source text NOT NULL CHECK (source IN ('app', 'dashboard')),
  version text NOT NULL,
  platform text NOT NULL,
  screen text,
  message text NOT NULL,
  stack text NOT NULL,
  happened_at timestamptz NOT NULL, -- corrected for the sender's clock
  received_at timestamptz NOT NULL,
  user_id uuid NOT NULL,
  phone_id uuid, -- which may not be in phones
  PRIMARY KEY (org_id, id),
  FOREIGN KEY (org_id, user_id) REFERENCES users (org_id, id)
);

CREATE INDEX crash_reports_by_arrival ON crash_reports (org_id, received_at, id);

GRANT SELECT, INSERT, DELETE ON phones, phone_unsent, crash_reports TO kilroy_app;
GRANT UPDATE (name, app_version, platform, reported_by, reported_at) ON phones TO kilroy_app;
GRANT SELECT ON held_reports TO kilroy_app;
