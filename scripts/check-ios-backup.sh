#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-or-later
# Starts a built iPhone app in a simulator, with the database folder that an earlier version left behind.
# Fails if the folder is still part of backups afterwards, or if its files changed. Needs a Mac.
set -euo pipefail
cd "$(dirname "$0")/.."

app=$1
id=com.wielandtech.kilroy
check=$PWD/mobile/ios/build/excluded-from-backup
xcrun --sdk iphonesimulator swiftc -target "$(uname -m)-apple-ios16.4-simulator" \
	scripts/excluded-from-backup.swift -o "$check"

phone=$(xcrun simctl create kilroy-backup-check com.apple.CoreSimulator.SimDeviceType.iPhone-17)
trap 'xcrun simctl delete "$phone"' EXIT
xcrun simctl bootstatus "$phone" -b
xcrun simctl install "$phone" "$app"

folder=$(xcrun simctl get_app_container "$phone" "$id" data)/Documents/SQLite
state() { xcrun simctl spawn "$phone" "$check" "$folder"; }

mkdir -p "$folder"
for file in fleet-old.db fleet-old.db-wal fleet-old.db-shm; do
	echo "unsent work in $file" >"$folder/$file"
done
before=$(cd "$folder" && cksum fleet-old.db*)
now=$(state)
if [[ $now != included ]]; then
	echo "Before the app starts, the folder should be part of backups, but is: $now" >&2
	exit 1
fi

xcrun simctl launch "$phone" "$id"
for _ in {1..60}; do
	now=$(state)
	[[ $now == excluded ]] && break
	sleep 1
done
if [[ $now != excluded ]]; then
	echo "The app's database is part of iPhone backups." >&2
	xcrun simctl spawn "$phone" log show --last 2m --style compact --predicate 'process == "KilroyFleet"' | tail -50 >&2
	exit 1
fi
if [[ $(cd "$folder" && cksum fleet-old.db*) != "$before" ]]; then
	echo "The app changed the files of an earlier version." >&2
	exit 1
fi
echo "The database folder is out of iPhone backups, and its files are unchanged."
