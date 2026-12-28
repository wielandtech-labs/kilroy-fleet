-- SPDX-License-Identifier: AGPL-3.0-or-later

-- +goose Up

-- What checks the codes of a secure tag. A tag without it is not secure. The UID is the one
-- read when the tag was registered, because the code does not cover the public ID: otherwise
-- a genuine code of one tag would pass under the public ID of another.
ALTER TABLE tags
  ADD COLUMN uid bytea CHECK (length(uid) = 7),
  ADD COLUMN key_version smallint CHECK (key_version BETWEEN 1 AND 255), -- of the master key
  ADD COLUMN read_key_number smallint CHECK (read_key_number BETWEEN 0 AND 4), -- the tag's own number for its file-read key
  ADD CONSTRAINT tags_secure_or_not CHECK (num_nulls(uid, key_version, read_key_number) IN (0, 3)),
  -- One chip is one tag, so that a tap cannot count once under each of two tags.
  ADD CONSTRAINT tags_one_per_chip UNIQUE (org_id, uid);

-- Which scan used a read of a secure tag. Only scans with a valid code are here. The primary
-- key decides if two requests send the same read at once.
CREATE TABLE used_counters (
  org_id uuid NOT NULL,
  tag_id uuid NOT NULL,
  counter integer NOT NULL CHECK (counter BETWEEN 0 AND 16777215),
  scan_id uuid NOT NULL,
  scanned_at timestamptz NOT NULL, -- corrected for the phone's clock
  number bigint GENERATED ALWAYS AS IDENTITY, -- the order in which they were judged
  PRIMARY KEY (org_id, tag_id, counter),
  FOREIGN KEY (org_id, tag_id) REFERENCES tags (org_id, id),
  FOREIGN KEY (org_id, scan_id) REFERENCES zone_scans (org_id, id)
);

ALTER TABLE scan_verdicts ADD COLUMN flags text[] NOT NULL DEFAULT '{}';

GRANT SELECT, INSERT ON used_counters TO kilroy_app;

-- A used read stays used. The role was never granted these; revoking them also undoes any
-- default privileges that the database's owner set up.
REVOKE UPDATE, DELETE, TRUNCATE ON used_counters FROM kilroy_app, PUBLIC;
