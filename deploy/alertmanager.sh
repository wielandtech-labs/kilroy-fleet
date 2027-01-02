#!/bin/sh
# SPDX-License-Identifier: AGPL-3.0-or-later
# Starts Alertmanager in the container of compose.yaml, which writes the emails about alerts and sends
# the sign of life. It cannot read settings from the environment, so this puts them in its file first.
set -eu
umask 077

fail() {
	echo "$1" >&2
	exit 1
}

quote() {
	printf '"%s"' "$(printf %s "$1" | sed 's/[\\"]/\\&/g')"
}

[ -n "$KILROY_ALERT_EMAIL" ] || fail "Set KILROY_ALERT_EMAIL in .env to the address that gets the alerts."
[ -n "$KILROY_SMTP_ADDR" ] && [ -n "$KILROY_SMTP_FROM" ] ||
	fail "Alerts need a mail server. Set KILROY_SMTP_ADDR and KILROY_SMTP_FROM in .env."
starttls=true
implicit=false
case "$KILROY_SMTP_SECURITY" in
"" | starttls) ;;
tls) implicit=true ;;
none) starttls=false ;;
*) fail "KILROY_SMTP_SECURITY must be starttls, tls or none." ;;
esac

file=/tmp/alertmanager.yml
cat >"$file" <<END
global:
  smtp_smarthost: $(quote "$KILROY_SMTP_ADDR")
  smtp_from: $(quote "$KILROY_SMTP_FROM")
  smtp_hello: $(quote "$KILROY_DOMAIN")
  smtp_require_tls: $starttls
  smtp_force_implicit_tls: $implicit
END
if [ -n "$KILROY_SMTP_USERNAME" ]; then
	printf %s "$KILROY_SMTP_PASSWORD" >/tmp/smtp-password
	cat >>"$file" <<END
  smtp_auth_username: $(quote "$KILROY_SMTP_USERNAME")
  smtp_auth_password_file: /tmp/smtp-password
END
fi
cat >>"$file" <<END
route:
  receiver: email
  group_by: [alertname]
  repeat_interval: 24h
  routes:
    - receiver: heartbeat
      matchers: ['alertname = "KilroyWatchdog"']
      group_wait: 0s
      group_interval: 5m
      repeat_interval: 4m # so that each interval sends one
receivers:
  - name: email
    email_configs:
      - to: $(quote "$KILROY_ALERT_EMAIL")
        send_resolved: true
        headers:
          Subject: 'Kilroy on $KILROY_DOMAIN: {{ if eq .Status "resolved" }}over: {{ end }}{{ (index .Alerts 0).Annotations.summary }}'
        html: ''
        text: |
          {{ range .Alerts }}{{ if eq .Status "resolved" }}This is over: {{ end }}{{ .Annotations.summary }}
          {{ .Annotations.description }}
          It began at {{ .StartsAt.UTC.Format "15:04 UTC on January 2, 2006" }}.

          {{ end }}What to do: https://github.com/wielandtech-labs/kilroy-fleet/blob/main/docs/SELF_HOSTING.md#what-the-alerts-mean
  - name: heartbeat
END
if [ -n "$KILROY_HEARTBEAT_URL" ]; then
	cat >>"$file" <<END
    webhook_configs:
      - url: $(quote "$KILROY_HEARTBEAT_URL")
        send_resolved: false
END
fi
exec alertmanager --config.file="$file" --storage.path=/alertmanager --cluster.listen-address=
