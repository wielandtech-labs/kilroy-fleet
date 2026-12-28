#!/bin/sh
# SPDX-License-Identifier: AGPL-3.0-or-later
# Fails if a built iPhone app can ask for the location or the microphone.
set -eu

usage=$(plutil -convert xml1 -o - "$1/Info.plist" | grep -o 'NS[A-Za-z]*UsageDescription')
echo "$usage"
echo "$usage" | grep -q '^NSCameraUsageDescription$' # the listing itself works
if echo "$usage" | grep -E 'Location|Microphone'; then
	echo "The app must not ask for these permissions." >&2
	exit 1
fi
