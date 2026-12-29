#!/bin/sh
# SPDX-License-Identifier: AGPL-3.0-or-later
# Fails if a built iPhone app can ask for the location or the microphone, or cannot read NFC tags.
set -eu

plist=$(plutil -convert xml1 -o - "$1/Info.plist")
usage=$(echo "$plist" | grep -oE '(NS|NFC)[A-Za-z]*UsageDescription')
echo "$usage"
echo "$usage" | grep -q '^NSCameraUsageDescription$' # the listing itself works
echo "$usage" | grep -q '^NFCReaderUsageDescription$'
echo "$plist" | grep -q '<string>D2760000850101</string>' # without it, an iPhone does not see an NTAG 424 DNA tag
if echo "$usage" | grep -E 'Location|Microphone'; then
	echo "The app must not ask for these permissions." >&2
	exit 1
fi
