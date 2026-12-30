#!/bin/sh
# SPDX-License-Identifier: AGPL-3.0-or-later
# Adds the first organization and a sample fleet to the server that `make dev` runs.
set -eu
cd "$(dirname "$0")/.."
. scripts/dev-env.sh

# Asked first, because the organization can only be added once.
if ! curl --silent --fail --output /dev/null "http://$KILROY_LISTEN_ADDR/readyz"; then
	echo "The development server does not answer. Start it with \`make dev\`, and run this in another terminal." >&2
	exit 1
fi
if ! link=$(server/bin/kilroy admin create --org "Example Freight" --name "Dana Reyes" --email dana@example.com); then
	echo "The sample fleet needs an empty database. To delete the development data, stop \`make dev\` and run:" >&2
	echo "  docker compose -f deploy/compose.dev.yaml down --volumes" >&2
	exit 1
fi
KILROY_RESET_LINK=$(echo "$link" | grep '^http')
export KILROY_RESET_LINK
exec python3 scripts/seed.py
