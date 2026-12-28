#!/bin/sh
# SPDX-License-Identifier: AGPL-3.0-or-later
# Runs the browser tests. Options go to Playwright.
set -eu
cd "$(dirname "$0")/.."

exec ./scripts/with-server.sh sh -c 'cd web && exec node_modules/.bin/playwright test --trace off "$@"' sh "$@"
