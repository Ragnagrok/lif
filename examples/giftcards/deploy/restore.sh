#!/usr/bin/env bash
# Puts the database as it was at a moment, or as near to now as there is, from the copies:
#   ./restore.sh                         the last that was copied
#   ./restore.sh '2027-01-15 13:05:00Z'  as it was then
# What there was is not deleted: it is put aside in the same volume, and its name is said.
set -euo pipefail
cd "$(dirname "$0")"
to=${1:-}
[ -z "$to" ] || to=$(date -u -d "$to" '+%Y-%m-%d %H:%M:%S.%6N+00')
docker compose stop app1 app2 worker backup db
docker compose run --rm --no-deps -T --entrypoint bash -e TO="$to" db -euo pipefail -c '
  data=/var/lib/postgresql/$PG_MAJOR/docker
  # the newest copy that had ended by then
  copy=
  for c in /backup/base/*Z; do
    at=$(basename "$c" | sed -E "s/(....)(..)(..)T(..)(..)(..)Z/\1-\2-\3 \4:\5:\6/")
    if [ -z "$TO" ] || [[ "$at" < "$TO" ]]; then copy=$c; fi
  done
  [ -n "$copy" ] || { echo "there is no copy of before $TO"; exit 1; }
  aside=
  if [ -d "$data" ]; then aside=$data.before-$(date -u +%Y%m%dT%H%M%SZ); mv "$data" "$aside"; fi
  install -d -m 700 -o postgres -g postgres "$data"
  tar -xf "$copy/base.tar.zst" --zstd -C "$data"
  # what it had written and had not copied yet
  if [ -z "$TO" ] && [ "$aside" ]; then install -d -o postgres -g postgres /backup/last; cp "$aside"/pg_wal/0* /backup/last/; fi
  { echo "restore_command = '"'"'cp /backup/wal/%f %p || cp /backup/last/%f %p'"'"'"
    echo "recovery_target_action = promote"
    [ -z "$TO" ] || echo "recovery_target_time = '"'"'$TO'"'"'"
  } >>"$data/postgresql.auto.conf"
  touch "$data/recovery.signal"
  chown -R postgres:postgres "$data"
  echo "from the copy $(basename "$copy")${aside:+; what there was is in $aside}"
'
docker compose up -d --wait db
until [ "$(docker compose exec -T db psql -U postgres -Atc 'select pg_is_in_recovery()')" = f ]; do sleep 0.5; done
docker compose exec -T db psql -U postgres -qc 'alter system reset recovery_target_time' -c 'alter system reset restore_command' -c 'alter system reset recovery_target_action'
docker compose up -d --wait # the proxy too, which in a new machine was not there
docker compose exec -T backup bash /backup.sh now
