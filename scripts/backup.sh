#!/usr/bin/env bash
# Nightly backup of the Catena database on the VM (run from cron, see runbook).
# Dumps as catena_owner, which owns every Catena table, so no superuser is needed.
# Keeps the last KEEP_DAYS days of dumps in BACKUP_DIR.
set -euo pipefail
cd "$(dirname "$0")/.."
BACKUP_DIR="${BACKUP_DIR:-/var/backups/catena}"
KEEP_DAYS="${KEEP_DAYS:-14}"
PG_DUMP="${PG_DUMP:-pg_dump}"

url=$(grep -E '^DATABASE_URL_MIGRATE=' .env.prod | cut -d= -f2-)
[[ -n "$url" ]] || { echo "DATABASE_URL_MIGRATE missing in .env.prod" >&2; exit 1; }

mkdir -p "$BACKUP_DIR"
umask 077
file="$BACKUP_DIR/catena-$(date -u +%Y%m%dT%H%M%SZ).dump"
"$PG_DUMP" --format=custom --file="$file.partial" "$url"
mv "$file.partial" "$file"
echo "backup written: $file ($(du -h "$file" | cut -f1))"

# Only this script's own dump files are pruned.
find "$BACKUP_DIR" -maxdepth 1 -name 'catena-*.dump' -mtime +"$KEEP_DAYS" -print -delete
