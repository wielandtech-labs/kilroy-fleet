#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-or-later
# Prints build=true if something changed since commit $1 that the Android app is built from or tried with.
# The generated API client does not count: `make check` type-checks it, and it has no native code.
set -euo pipefail
cd "$(dirname "$0")/.."

changed=$(git diff --name-only "$1" HEAD -- \
  mobile ':(exclude)mobile/api/*.gen.ts' \
  Makefile scripts/app-changed.sh scripts/check-android-app.sh \
  scripts/check-fake-scanner.sh scripts/emulator.py scripts/kilroy_api.py scripts/seed.py \
  scripts/start-emulator.sh scripts/test_android.py scripts/test_walkaround.py scripts/with-server.sh \
  server/internal/phonesync server/internal/server/sync.go server/queries/sync.sql \
  server/internal/inspections server/queries/inspections.sql \
  .github/workflows/ci.yml)
if [[ -n $changed ]]; then echo build=true; else echo build=false; fi
