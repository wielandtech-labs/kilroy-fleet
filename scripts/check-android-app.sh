#!/bin/sh
# SPDX-License-Identifier: AGPL-3.0-or-later
# Fails if a built Android app asks for a permission that it should not have, or cannot read NFC tags.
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
