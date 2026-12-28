-- SPDX-License-Identifier: AGPL-3.0-or-later

-- +goose Up

ALTER TABLE sites ADD COLUMN status text NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'retired'));

-- A retired site's name can be given to another one.
DROP INDEX sites_name_key;
CREATE UNIQUE INDEX sites_name_key ON sites (org_id, lower(name)) WHERE status = 'active';
