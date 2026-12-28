#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-or-later
# Prints build=true if the last commit changed something that the driver app is built from.
# The generated API client does not count: `make check` type-checks it, and it has no native code.
set -euo pipefail
cd "$(dirname "$0")/.."

changed=$(git diff --name-only HEAD^1 HEAD -- \
  mobile ':(exclude)mobile/api/*.gen.ts' \
  Makefile scripts/app-changed.sh scripts/check-android-app.sh scripts/check-ios-app.sh \
  .github/workflows/ci.yml)
if [[ -n $changed ]]; then echo build=true; else echo build=false; fi
