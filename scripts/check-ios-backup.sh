#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-or-later
# Starts a built iPhone app in a simulator, with the databases and unsent photos that an earlier version left
# behind. Fails if a folder with them is still part of backups afterwards, or if the files changed. Needs a Mac.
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

documents=$(xcrun simctl get_app_container "$phone" "$id" data)/Documents
files=(SQLite/fleet-old.db SQLite/fleet-old.db-wal SQLite/fleet-old.db-shm photos/old.jpg)
state() {
	for folder in SQLite photos; do
		echo "$folder $(xcrun simctl spawn "$phone" "$check" "$documents/$folder")"
	done
}
sums() { (cd "$documents" && cksum "${files[@]}"); }

mkdir -p "$documents/SQLite" "$documents/photos"
for file in "${files[@]}"; do
	echo "unsent work in $file" >"$documents/$file"
done
before=$(sums)
now=$(state)
if [[ $now != $'SQLite included\nphotos included' ]]; then
	printf 'Before the app starts, both folders should be part of backups, but this is what iOS says:\n%s\n' "$now" >&2
	exit 1
fi

xcrun simctl launch "$phone" "$id"
wanted=$'SQLite excluded\nphotos excluded'
for _ in {1..60}; do
	now=$(state)
	[[ $now == "$wanted" ]] && break
	sleep 1
done
if [[ $now != "$wanted" ]]; then
	printf "The app's databases or photos are part of iPhone backups:\n%s\n" "$now" >&2
	xcrun simctl spawn "$phone" log show --last 2m --style compact --predicate 'process == "KilroyFleet"' | tail -50 >&2
	exit 1
fi
if [[ $(sums) != "$before" ]]; then
	echo "The app changed the files of an earlier version." >&2
	exit 1
fi
echo "The database and photo folders are out of iPhone backups, and their files are unchanged."
