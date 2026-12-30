#!/bin/sh
# SPDX-License-Identifier: AGPL-3.0-or-later
# Fails if the JavaScript bundle $2 of a built app has the fake scanner of the end-to-end test although
# $1 is `absent`, or does not have it although $1 is `present`.
set -eu

# From mobile/fake-scanner/FakeScanner.tsx, and a text that every build has. Compiled JavaScript keeps both readable.
marker='Fake scanner for tests'
always='Sign and submit'

grep -q "$marker" "$(dirname "$0")/../mobile/fake-scanner/FakeScanner.tsx" || { echo "The fake scanner has another marker." >&2; exit 1; }
grep -aqF "$always" "$2" || { echo "$2 is not the app's bundle, or its texts cannot be read." >&2; exit 1; }
if grep -aqF "$marker" "$2"; then found=present; else found=absent; fi
if [ "$found" != "$1" ]; then
	echo "The fake scanner must be $1 in this app, but it is $found." >&2
	exit 1
fi
echo "The fake scanner is $found"
