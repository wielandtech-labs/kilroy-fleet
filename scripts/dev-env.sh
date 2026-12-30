# SPDX-License-Identifier: AGPL-3.0-or-later
# shellcheck shell=sh
# The settings of the development server, for scripts/dev.sh and scripts/seed.sh.
export KILROY_DATABASE_URL='postgres://kilroy:kilroy@127.0.0.1:5433/kilroy?sslmode=disable'
export KILROY_LISTEN_ADDR=127.0.0.1:8080
export KILROY_PUBLIC_URL='http://localhost:5173'
export KILROY_PHOTO_DIR=server/bin/dev-photos
