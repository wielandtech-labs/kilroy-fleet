-- SPDX-License-Identifier: AGPL-3.0-or-later

-- +goose Up

-- The device creates the ID, so it is unique only within an org. The content is in the photo
-- storage under object_id, which no other upload ever uses.
CREATE TABLE photos (
  id uuid NOT NULL,
  org_id uuid NOT NULL REFERENCES orgs (id),
  object_id uuid NOT NULL UNIQUE,
  uploader_id uuid NOT NULL,
  received_sha256 bytea NOT NULL CHECK (length(received_sha256) = 32),
  -- What was stored, which has less metadata than what was received.
  stored_sha256 bytea NOT NULL CHECK (length(stored_sha256) = 32),
  first_sent_at timestamptz NOT NULL,
  last_sent_at timestamptz NOT NULL,
  -- Null while the content is not known to be in the storage.
  stored_at timestamptz,
  PRIMARY KEY (org_id, id),
  FOREIGN KEY (org_id, uploader_id) REFERENCES users (org_id, id)
);

CREATE INDEX photos_by_last_sent ON photos (org_id, last_sent_at);

-- Content that must still be deleted from the storage.
CREATE TABLE removed_photos (
  object_id uuid PRIMARY KEY,
  org_id uuid NOT NULL REFERENCES orgs (id),
  removed_at timestamptz NOT NULL
);

-- These find the records that name a photo.
CREATE INDEX zone_scans_by_photo ON zone_scans USING gin (photo_ids);
CREATE INDEX answers_by_photo ON answers USING gin (defect_photo_ids);
CREATE INDEX defect_events_by_photo ON defect_events USING gin (photo_ids);

GRANT SELECT, INSERT, DELETE ON photos, removed_photos TO kilroy_app;
GRANT UPDATE (stored_sha256, last_sent_at, stored_at) ON photos TO kilroy_app;
