#!/usr/bin/env bash
# The demonstration's data as they are at the beginning, in the database of the project that is on Vercel: ALL THAT IT HAS IS LOST.
# Demo.hgo asks for thousands of things one after the other, and each would cross the world: it does it in a Postgres of here,
# and what it leaves goes at once. FROM is that Postgres, as a superuser's address, and PSQL how psql and pg_dump are run, of the
# same version as the other. ADDRESS is where it is seen, SECRET has to be the server's, for what is sealed with it, and
# STAFF_PASSWORD is of who runs the platform. Whoever is there is sent away, and if a server is back before the tables are
# taken, and one waits for the other, nothing is changed and it is tried again.
set -euo pipefail
: "${FROM:?}" "${ADDRESS:?}" "${SECRET:?}" "${STAFF_PASSWORD:?}"
cd "$(dirname "$0")/../.."
PSQL=${PSQL:-}
dump=$(mktemp)
trap 'rm -f "$dump"; $PSQL psql "$FROM/postgres" -qc "drop database if exists giftcards_demo"' EXIT
$PSQL psql "$FROM/postgres" -qc 'create database giftcards_demo'
DATABASE_URL="$FROM/giftcards_demo" hago run Demo.hgo
{ echo "select pg_terminate_backend(pid) from pg_stat_activity where datname = current_database() and usename = current_user and pid <> pg_backend_pid();"
  echo 'drop schema public cascade; create schema public;';  $PSQL pg_dump --no-owner --no-privileges "$FROM/giftcards_demo" | grep -v '^CREATE SCHEMA public'; } >"$dump"
load() { (cd deploy/out/vercel && DUMP=$dump PSQL=$PSQL vercel env run -e production -- bash -c '$PSQL psql "$DATABASE_URL_UNPOOLED" -q -1 -v ON_ERROR_STOP=1 -f - <"$DUMP" >/dev/null'); }
load || load || load
echo "The demonstration is as at the beginning. Deploy again, for the servers to forget what they knew of the tables"
