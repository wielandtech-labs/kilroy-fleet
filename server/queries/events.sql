-- SPDX-License-Identifier: AGPL-3.0-or-later

-- name: InsertEvent :exec
INSERT INTO events (id, org_id, type, site_id, alert, at, payload) VALUES (@id, @org_id, @type, @site_id, @alert, @at, @payload);

-- name: EventVehicle :one
-- The vehicle and its site, as an event names them.
SELECT v.unit_number, v.site_id, s.name AS site_name, s.time_zone
FROM vehicles v JOIN sites s ON s.org_id = v.org_id AND s.id = v.site_id
WHERE v.org_id = @org_id AND v.id = @id;

-- name: EventToDispatch :one
-- Finds nothing if the event was dispatched before.
SELECT type, site_id, alert FROM events WHERE org_id = @org_id AND id = @id AND dispatched_at IS NULL FOR UPDATE;

-- name: MarkEventDispatched :exec
UPDATE events SET dispatched_at = @at WHERE org_id = @org_id AND id = @id;

-- name: DeleteEventsBefore :execrows
-- Their deliveries go too.
DELETE FROM events WHERE at < @before;

-- name: ListUserAlerts :many
SELECT site_id, alert FROM user_alerts WHERE org_id = @org_id AND user_id = @user_id ORDER BY site_id, alert;

-- name: DeleteUserAlerts :exec
DELETE FROM user_alerts WHERE org_id = @org_id AND user_id = @user_id;

-- name: InsertUserAlerts :exec
INSERT INTO user_alerts (org_id, user_id, site_id, alert) SELECT @org_id, @user_id, @site_id, unnest(@alerts::text[]);

-- name: InsertEmailDeliveries :many
-- One for each active user who wants the alert from the site and still has a role that may see
-- what it is about.
INSERT INTO email_deliveries (org_id, event_id, user_id, updated_at)
SELECT a.org_id, @event_id, a.user_id, @now
FROM user_alerts a JOIN users u ON u.org_id = a.org_id AND u.id = a.user_id
WHERE a.org_id = @org_id AND a.site_id = @site_id AND a.alert = @alert AND u.active
  AND EXISTS (SELECT FROM user_roles r WHERE r.org_id = a.org_id AND r.user_id = a.user_id AND r.role = ANY(@roles::text[]))
RETURNING user_id;

-- name: GetEmailDelivery :one
SELECT d.status, e.alert, e.payload, u.name, u.email, u.active
FROM email_deliveries d
  JOIN events e ON e.org_id = d.org_id AND e.id = d.event_id
  JOIN users u ON u.org_id = d.org_id AND u.id = d.user_id
WHERE d.org_id = @org_id AND d.event_id = @event_id AND d.user_id = @user_id;

-- name: MoveEmailDelivery :execrows
-- Changes nothing if someone else moved the delivery first.
UPDATE email_deliveries SET status = @to_status, updated_at = @now
WHERE org_id = @org_id AND event_id = @event_id AND user_id = @user_id AND status = @from_status;

-- name: ListWebhooks :many
SELECT id, url, event_types, created_at FROM webhooks WHERE org_id = @org_id AND id > @after_id ORDER BY id LIMIT @max_rows;

-- name: GetWebhook :one
SELECT id, url, event_types, created_at FROM webhooks WHERE org_id = @org_id AND id = @id;

-- name: InsertWebhook :exec
INSERT INTO webhooks (id, org_id, url, event_types, secret, created_at) VALUES (@id, @org_id, @url, @event_types, @secret, @created_at);

-- name: UpdateWebhook :exec
UPDATE webhooks SET url = @url, event_types = @event_types WHERE org_id = @org_id AND id = @id;

-- name: DeleteWebhook :exec
DELETE FROM webhooks WHERE org_id = @org_id AND id = @id;

-- name: ListWebhooksFor :many
SELECT id FROM webhooks WHERE org_id = @org_id AND @type::text = ANY(event_types) ORDER BY id;

-- name: InsertWebhookDelivery :exec
INSERT INTO webhook_deliveries (id, org_id, webhook_id, event_id) VALUES (@id, @org_id, @webhook_id, @event_id);

-- name: GetWebhookDelivery :one
SELECT d.status, d.event_id, w.url, w.secret, e.payload
FROM webhook_deliveries d
  JOIN webhooks w ON w.org_id = d.org_id AND w.id = d.webhook_id
  JOIN events e ON e.org_id = d.org_id AND e.id = d.event_id
WHERE d.org_id = @org_id AND d.id = @id;

-- name: InsertWebhookAttempt :execrows
-- Adds nothing if the webhook was deleted in the meantime.
INSERT INTO webhook_attempts (org_id, delivery_id, number, at, response_status, error)
SELECT d.org_id, d.id, 1 + (SELECT count(*) FROM webhook_attempts a WHERE a.org_id = d.org_id AND a.delivery_id = d.id), @at,
  sqlc.narg('response_status'), sqlc.narg('error')
FROM webhook_deliveries d WHERE d.org_id = @org_id AND d.id = @delivery_id
FOR UPDATE;

-- name: SetWebhookDeliveryStatus :exec
UPDATE webhook_deliveries SET status = @status WHERE org_id = @org_id AND id = @id;

-- name: ListWebhookDeliveries :many
-- The latest first. After the first page, before_id is the last one on the previous page.
SELECT d.id, d.event_id, e.type, e.at, d.status
FROM webhook_deliveries d JOIN events e ON e.org_id = d.org_id AND e.id = d.event_id
WHERE d.org_id = @org_id AND d.webhook_id = @webhook_id AND (sqlc.narg('before_id')::uuid IS NULL OR d.id < sqlc.narg('before_id'))
ORDER BY d.id DESC
LIMIT @max_rows;

-- name: ListWebhookAttempts :many
SELECT delivery_id, number, at, response_status, error FROM webhook_attempts
WHERE org_id = @org_id AND delivery_id = ANY(@delivery_ids::uuid[])
ORDER BY delivery_id, number;
