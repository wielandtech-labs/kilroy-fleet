#!/bin/sh
# SPDX-License-Identifier: AGPL-3.0-or-later
# Runs Postgres, the server and the dashboard until one stops or you press Ctrl+C.
set -eu
cd "$(dirname "$0")/.."

(cd server && go build -o bin/kilroy ./cmd/kilroy)

server= web=
cleanup() {
	trap - EXIT INT TERM
	kill $server $web 2>/dev/null || true
	wait
	docker compose -f deploy/compose.dev.yaml stop
}
trap cleanup EXIT
trap 'exit 0' INT TERM

docker compose -f deploy/compose.dev.yaml up --detach --wait

export KILROY_DATABASE_URL='postgres://kilroy:kilroy@127.0.0.1:5433/kilroy?sslmode=disable'
export KILROY_PUBLIC_URL='http://localhost:5173'
export KILROY_PHOTO_DIR=server/bin/dev-photos
server/bin/kilroy migrate
server/bin/kilroy serve &
server=$!
(cd web && exec node_modules/.bin/vite) &
web=$!

while kill -0 $server 2>/dev/null && kill -0 $web 2>/dev/null; do
	sleep 1
done
echo "The server or the dashboard stopped." >&2
exit 1
