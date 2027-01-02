#!/bin/sh
# SPDX-License-Identifier: AGPL-3.0-or-later
# Saves a backup of the server that compose.yaml in this folder runs, in backups/ beside it, and then
# deletes backups that are older than KEEP_DAYS, 14 if that is not set. Options go to `kilroy backup`.
set -eu
cd "$(dirname "$0")"
umask 077 # only you can read the files
mkdir -p backups
file=backups/kilroy-$(date -u +%Y-%m-%dT%H%M%SZ).tar
[ ! -e "$file" ] || { echo "$file exists already" >&2; exit 1; }
trap 'rm -f "$file.part"' EXIT

status=0
docker compose exec -T server kilroy backup --file - "$@" >"$file.part" || status=$?
# 3 means that the backup is good, but that some photos were already lost.
[ $status -eq 0 ] || [ $status -eq 3 ] || exit $status
mv "$file.part" "$file"
echo "$file"
find backups -name 'kilroy-*.tar' -mtime "+${KEEP_DAYS:-14}" -delete
# The server warns that there is no recent backup unless it is told that the file is complete.
docker compose exec -T server kilroy backup confirm >&2
exit $status
