#!/bin/sh
# SPDX-License-Identifier: AGPL-3.0-or-later
# Fails if a built Android app asks for a permission that it should not have, cannot read NFC tags, or
# has the fake scanner of the end-to-end test. With `present` as $2, it fails if the app does not have that.
set -eu

aapt2=$(find "$ANDROID_HOME/build-tools" -name aapt2 | sort -V | tail -n 1)
permissions=$("$aapt2" dump permissions "$1")
echo "$permissions"
echo "$permissions" | grep -q 'android.permission.CAMERA' # the listing itself works
echo "$permissions" | grep -q 'android.permission.NFC'
if echo "$permissions" | grep -E 'LOCATION|RECORD_AUDIO|SYSTEM_ALERT_WINDOW|EXTERNAL_STORAGE'; then
	echo "The app must not ask for these permissions." >&2
	exit 1
fi

bundle=$(mktemp)
trap 'rm -f "$bundle"' EXIT
unzip -p "$1" assets/index.android.bundle >"$bundle"
"$(dirname "$0")/check-fake-scanner.sh" "${2:-absent}" "$bundle"
