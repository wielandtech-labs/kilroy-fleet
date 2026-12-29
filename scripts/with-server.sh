#!/bin/sh
# SPDX-License-Identifier: AGPL-3.0-or-later
# Runs a command while server/bin/kilroy runs with a Postgres that is thrown away. The first admin
# is dana@example.com, who chooses a password with KILROY_RESET_LINK. The server's log goes to the file
# KILROY_SERVER_LOG, if that is set.
set -eu
cd "$(dirname "$0")/.."

server= postgres= photos=
cleanup() {
	trap - EXIT INT TERM
	[ -z "$server" ] || kill "$server" 2>/dev/null || true
	[ -z "$postgres" ] || docker rm --force --volumes "$postgres" >/dev/null
	[ -z "$photos" ] || rm -rf "$photos"
}
trap cleanup EXIT
trap 'exit 1' INT TERM

postgres=$(docker run --detach --publish 127.0.0.1::5432 --env POSTGRES_PASSWORD=kilroy postgres:18-alpine)
# Its first start listens only on a socket, so ask over TCP.
tries=0
until docker exec "$postgres" pg_isready --quiet --host=127.0.0.1; do
	tries=$((tries + 1))
	[ $tries -lt 60 ] || { echo "Postgres did not start." >&2; exit 1; }
	sleep 1
done

export KILROY_DATABASE_URL="postgres://postgres:kilroy@$(docker port "$postgres" 5432/tcp)/postgres?sslmode=disable"
export KILROY_LISTEN_ADDR=127.0.0.1:18080
export KILROY_PUBLIC_URL=http://localhost:18080
export KILROY_LOG_LEVEL="${KILROY_LOG_LEVEL:-warn}"
photos=$(mktemp -d)
export KILROY_PHOTO_DIR="$photos"
server/bin/kilroy migrate
KILROY_RESET_LINK=$(server/bin/kilroy admin create --org "Example Freight" --name "Dana Reyes" --email dana@example.com | grep '^http')
export KILROY_RESET_LINK
if [ -n "${KILROY_SERVER_LOG:-}" ]; then
	mkdir -p "$(dirname "$KILROY_SERVER_LOG")"
	server/bin/kilroy serve >"$KILROY_SERVER_LOG" 2>&1 &
else
	server/bin/kilroy serve &
fi
server=$!

"$@"
