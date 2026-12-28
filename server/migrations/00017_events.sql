-- SPDX-License-Identifier: AGPL-3.0-or-later

-- +goose Up

-- What happened, for emails and webhooks. Each event is saved in the transaction of the change
-- itself, so a change that is undone sends nothing. The payload is the exact text that webhooks
-- get, so that every try has the same signature; jsonb would not keep it.
CREATE TABLE events (
  id uuid NOT NULL,
  org_id uuid NOT NULL,
  type text NOT NULL CHECK (type IN (
    'defect.reported', 'defect.changed', 'certification.signed', 'inspection.submitted', 'inspection.amended',
    'inspection.missed', 'hold.placed', 'hold.released'
  )),
  site_id uuid NOT NULL,
  alert text CHECK (alert IN ('safety_defect', 'hold', 'missed_inspection')), -- the email it causes, if any
  at timestamptz NOT NULL,
  payload json NOT NULL,
  dispatched_at timestamptz, -- when the server worked out who gets it
  PRIMARY KEY (org_id, id),
  FOREIGN KEY (org_id, site_id) REFERENCES sites (org_id, id)
);

CREATE INDEX events_by_time ON events (at);

-- The emails that a user wants from a site.
CREATE TABLE user_alerts (
  org_id uuid NOT NULL,
  user_id uuid NOT NULL,
  site_id uuid NOT NULL,
  alert text NOT NULL CHECK (alert IN ('safety_defect', 'hold', 'missed_inspection')),
  PRIMARY KEY (org_id, user_id, site_id, alert),
  FOREIGN KEY (org_id, user_id) REFERENCES users (org_id, id),
  FOREIGN KEY (org_id, site_id) REFERENCES sites (org_id, id)
);

CREATE INDEX user_alerts_by_site ON user_alerts (org_id, site_id, alert);

-- One email to one person about one event. It is 'sending' from just before the mail server gets
-- the end of the message until its answer is saved. If the server stops in between, nobody knows
-- whether the email went out: it becomes 'unknown' and is not sent again.
CREATE TABLE email_deliveries (
  org_id uuid NOT NULL,
  event_id uuid NOT NULL,
  user_id uuid NOT NULL,
  status text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'sending', 'sent', 'failed', 'unknown', 'cancelled')),
  updated_at timestamptz NOT NULL,
  PRIMARY KEY (org_id, event_id, user_id),
  FOREIGN KEY (org_id, event_id) REFERENCES events (org_id, id) ON DELETE CASCADE,
  FOREIGN KEY (org_id, user_id) REFERENCES users (org_id, id)
);

CREATE TABLE webhooks (
  id uuid NOT NULL,
  org_id uuid NOT NULL REFERENCES orgs (id),
  url text NOT NULL CHECK (url <> ''),
  event_types text[] NOT NULL CHECK (cardinality(event_types) > 0),
  secret bytea NOT NULL CHECK (length(secret) = 32),
  created_at timestamptz NOT NULL,
  PRIMARY KEY (org_id, id)
);

CREATE TABLE webhook_deliveries (
  id uuid NOT NULL,
  org_id uuid NOT NULL,
  webhook_id uuid NOT NULL,
  event_id uuid NOT NULL,
  status text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'delivered', 'failed')),
  PRIMARY KEY (org_id, id),
  UNIQUE (org_id, webhook_id, event_id),
  FOREIGN KEY (org_id, webhook_id) REFERENCES webhooks (org_id, id) ON DELETE CASCADE,
  FOREIGN KEY (org_id, event_id) REFERENCES events (org_id, id) ON DELETE CASCADE
);

CREATE INDEX webhook_deliveries_by_event ON webhook_deliveries (org_id, event_id);

-- Every try of a delivery, numbered from 1.
CREATE TABLE webhook_attempts (
  org_id uuid NOT NULL,
  delivery_id uuid NOT NULL,
  number integer NOT NULL CHECK (number > 0),
  at timestamptz NOT NULL,
  response_status integer,
  error text CHECK (error IN ('address_not_allowed', 'dns_failed', 'tls_failed', 'timeout', 'connection_failed', 'bad_status')),
  PRIMARY KEY (org_id, delivery_id, number),
  FOREIGN KEY (org_id, delivery_id) REFERENCES webhook_deliveries (org_id, id) ON DELETE CASCADE
);

-- The deadlines at which inspections were missed. There is one message for each, sent once no
-- vehicle of the site has any of the grace period left.
CREATE TABLE missed_deadlines (
  org_id uuid NOT NULL,
  site_id uuid NOT NULL,
  deadline_at timestamptz NOT NULL,
  announced boolean NOT NULL DEFAULT false,
  PRIMARY KEY (org_id, site_id, deadline_at),
  FOREIGN KEY (org_id, site_id) REFERENCES sites (org_id, id)
);

CREATE INDEX missed_deadlines_to_announce ON missed_deadlines (org_id) WHERE NOT announced;

-- Deleting an event or a webhook also deletes its deliveries, for which the role needs no grant.
GRANT SELECT, INSERT, DELETE ON events, user_alerts, webhooks TO kilroy_app;
GRANT UPDATE (dispatched_at) ON events TO kilroy_app;
GRANT UPDATE (url, event_types) ON webhooks TO kilroy_app;
GRANT SELECT, INSERT ON email_deliveries, webhook_deliveries, webhook_attempts, missed_deadlines TO kilroy_app;
GRANT UPDATE (status, updated_at) ON email_deliveries TO kilroy_app;
GRANT UPDATE (status) ON webhook_deliveries TO kilroy_app;
GRANT UPDATE (announced) ON missed_deadlines TO kilroy_app;
