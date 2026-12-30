#!/usr/bin/env bash
# Goes to another version, or back to one, with no stop: ./update.sh TAG
# The tables first, which the version that is there has to be able to go on with; then one server, and when it
# answers, the other. If the first does not answer, the other goes on with what there was.
set -euo pipefail
cd "$(dirname "$0")"
new=${1:?which version}
env=${COMPOSE_ENV_FILES:-.env}
old=$(sed -n 's/^TAG=//p' "$env")
at() { sed -i "s/^TAG=.*/TAG=$1/" "$env"; }
at "$new"
docker compose run --rm -T migrate || { at "$old"; echo "the tables were not changed, and nothing else was"; exit 1; }
answers() { # a worker has nothing to answer: it is enough that it goes on
  for _ in $(seq 120); do
    if [ "$1" = worker ]; then sleep 3; [ "$(docker compose ps --status running -q worker)" ] && return; fi
    docker compose exec -T "$1" /app/server ready 8080 >/dev/null 2>&1 && return
    sleep 0.5
  done
  return 1
}
for one in app1 app2 worker; do
  if ! { docker compose up -d --no-deps "$one" && answers "$one"; }; then
    docker compose logs --tail 20 "$one"
    at "$old"
    docker compose up -d --no-deps app1 app2 worker
    echo "$one did not answer with $new: all is with $old"
    exit 1
  fi
done
echo "$old -> $new"
