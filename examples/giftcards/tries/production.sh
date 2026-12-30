#!/usr/bin/env bash
# What is in deploy, for as long as it is said, while people buy and spend (People.hgo) and everything that may happen to it happens:
# new versions, a server that dies, a Postgres that is begun again, that dies or that does not answer, a proxy that is begun again.
#   tries/production.sh MINUTES PEOPLE TAG OTHER-TAG
# It wants the images giftcards:TAG and giftcards:OTHER-TAG, what is in deploy running with the demonstration's data, and in PEOPLE_AT
# where People.hgo was built. What it does goes to $OUT/events, and what there was to say of the people to $OUT/people.
set -euo pipefail
minutes=$1 people=$2 tags=("$3" "$4")
cd "$(dirname "$0")/../deploy"
out=${OUT:-out/trial}; mkdir -p "$out"
env=${COMPOSE_ENV_FILES:-.env}
at=$(sed -n 's/^ADDRESS=//p' "$env")
ask() { docker compose exec -T db psql -U postgres giftcards -Atc "$1"; }
say() { echo "$(date -u +%H:%M:%S) $*" >>"$out/events"; }
# by its process, as if it had died: who is stopped by docker is not begun again
die() { kill -9 "$(docker inspect -f '{{.State.Pid}}' "$(docker compose ps -q "$1")")"; }
size() { docker stats --no-stream --format '{{.Name}} {{.MemUsage}}' $(docker compose ps -q app1 app2 worker db) | sed 's/^[^ ]*-\([a-z0-9]*\)-1 \([^ ]*\) .*/\1 \2/' | tr '\n' ' '; }
"$PEOPLE_AT" "$at" $((minutes * 60)) "$people" >"$out/people" 2>&1 &
going=$!
n=0
# until they end, who do not count the time that the machine was suspended
while kill -0 $going 2>/dev/null; do
  case $((n % 10)) in
    0|5) t=${tags[$((n / 5 % 2))]}; say "version $t: $(./update.sh "$t" 2>&1 | tail -1)" ;;
    1) say "app1 dies"; die app1 ;;
    2) say "Postgres is begun again"; docker compose restart db >/dev/null 2>&1 ;;
    3) say "the worker dies"; die worker ;;
    4) say "Postgres does not answer for 20 s"; docker pause "$(docker compose ps -q db)" >/dev/null; sleep 20; docker unpause "$(docker compose ps -aq db)" >/dev/null ;;
    6) say "app2 dies"; die app2 ;;
    7) say "Postgres dies"; die db ;;
    8) say "the proxy is begun again"; docker compose restart proxy >/dev/null 2>&1 ;;
    9) say "a copy: $(docker compose exec -T backup bash /backup.sh now 2>&1 | tail -1)" ;;
  esac
  sleep "${PAUSE:-45}"
  say "$(size)"
  n=$((n + 1))
done
wait $going && ok=0 || ok=$?
wrong=$(ask "select count(*) from (select c.id from codes c join sales s on s.id = c.sale_id left join redemptions r on r.code_id = c.id where c.amount is not null group by c.id having c.amount - coalesce(sum(r.amount), 0) <> c.balance) x")
twice=$(ask "select count(*) from (select reference from orders group by reference having count(*) > 1) x")
failed=$(ask "select count(*) from lif_jobs where failed_at is not null")
say "$n things happened; cards whose sum is wrong: $wrong; purchases made twice: $twice; jobs that were given up: $failed"
tail -1 "$out/events"; cat "$out/people"
[ "$ok$wrong$twice" = 000 ]
