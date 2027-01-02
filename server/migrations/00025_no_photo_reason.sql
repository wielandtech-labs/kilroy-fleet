-- SPDX-License-Identifier: AGPL-3.0-or-later

-- +goose Up

-- Why a driver took no photo of a defect, in the signed record and in the history of the defect.
ALTER TABLE answers
  ADD COLUMN no_photo_reason text CHECK (no_photo_reason IN ('camera_broken', 'camera_blocked', 'other')),
  ADD CONSTRAINT answers_reason_replaces_photo CHECK (no_photo_reason IS NULL OR (result = 'defect' AND defect_photo_ids = '{}'));

ALTER TABLE defect_events
  ADD COLUMN no_photo_reason text CHECK (no_photo_reason IN ('camera_broken', 'camera_blocked', 'other')),
  ADD CONSTRAINT defect_events_reason_replaces_photo CHECK (no_photo_reason IS NULL OR (inspection_id IS NOT NULL AND photo_ids = '{}'));
