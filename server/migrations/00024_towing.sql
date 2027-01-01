-- SPDX-License-Identifier: AGPL-3.0-or-later

-- +goose Up

-- Which vehicles can have trailers in a walkaround, and which can be added as one. A type can be both.
ALTER TABLE vehicle_types
  ADD COLUMN can_tow boolean NOT NULL DEFAULT false,
  ADD COLUMN can_be_towed boolean NOT NULL DEFAULT false;

-- Until now the driver app decided by the name, with these rules. This changes every row, also those
-- that stay false, so that the trigger on the table sends every type to the phones again. The
-- collation makes the letters mean the same as in the app, whatever the database's language is.
UPDATE vehicle_types SET
  can_tow = name COLLATE "C" !~* 'trailer|bus([^a-z0-9_]|$)',
  can_be_towed = name COLLATE "C" ~* 'trailer' OR name COLLATE "C" !~* 'tractor|truck|bus([^a-z0-9_]|$)';
