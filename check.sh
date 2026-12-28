#!/usr/bin/env bash
# Everything that is checked of Líf, but bench. It wants a Postgres (DATABASE_URL), where it
# makes databases of its own and drops them, and hago: from $HAGO, or built from a clone of
# Ragnagrok/hago next to this repository, or the one on the PATH. With a clone of
# Ragnagrok/vef next to it too, the example's portal is built, and driven if Playwright is
# there (node_modules, or PLAYWRIGHT). PARTS=flows is only that part.
set -euo pipefail
cd "$(dirname "$0")"
: "${DATABASE_URL:?is the address of a Postgres}"
if [ -z "${HAGO:-}" ] && [ -d ../hago ]; then
  (cd ../hago && cabal build -v0 exe:hago)
  HAGO=$(cd ../hago && cabal list-bin -v0 exe:hago)
fi
export HAGO=${HAGO:-$(command -v hago)}
here=$PWD
tmp=$(mktemp -d)
mkdir "$tmp/bin"
ln -s "$HAGO" "$tmp/bin/hago"
export PATH=$tmp/bin:$PATH

# a database of its own for what is not a test, which has one already
databases=()
cat >"$tmp/databases.go" <<'G'
package main

import (
	"context"
	"os"

	"github.com/jackc/pgx/v5"
)

func main() {
	c, err := pgx.Connect(context.Background(), os.Getenv("DATABASE_URL"))
	if err == nil {
		_, err = c.Exec(context.Background(), os.Args[1])
	}
	if err != nil {
		println(err.Error())
		os.Exit(1)
	}
}
G
go build -o "$tmp/sql" "$tmp/databases.go"
all=$DATABASE_URL
finish() {
  code=$?
  [ ! -f "$tmp/pid" ] || kill "$(cat "$tmp/pid")" 2>/dev/null || true
  for d in "${databases[@]}"; do DATABASE_URL=$all "$tmp/sql" "drop database if exists $d with (force)" || true; done
  rm -rf "$tmp"
  exit $code
}
trap finish EXIT
database() {
  "$tmp/sql" "create database $1"
  databases+=("$1")
}
at() { python3 -c 'import sys, urllib.parse as u; print(u.urlsplit(sys.argv[1])._replace(path="/" + sys.argv[2]).geturl())' "$DATABASE_URL" "$1"; }

hago fmt --check $(git ls-files '*.hgo')
test -z "$(gofmt -l .)" || { gofmt -l .; exit 1; }
go vet ./...
go test ./...
go run ./cmd/lif new "$tmp/app" -replace "$here"
n=lif_check_$$
for t in queue crowd line away till money demo; do database "${n}_$t"; done

# The parts do not depend on each other, and go at once: each says all when it ends
flows() { hago test -i . tries/FlowTest.hgo && hago test -i . tries/SheetTest.hgo; }
# an application of someone else, and Schema.hgo is the one that the migrations make
applications() {
  for app in "$tmp/app" examples/boxoffice; do
    (cd "$app" && hago verify && hago run Lif.hgo check && hago build Server.hgo -o "$tmp/program")
    echo "ok   $app"
  done
  cd examples/giftcards && hago run Lif.hgo check && hago test -i .
}
jobs_() {
  DATABASE_URL=$(at "${n}_queue") hago run -i . tries/Queue.hgo
  DATABASE_URL=$(at "${n}_crowd") hago run -i . tries/Crowd.hgo
  DATABASE_URL=$(at "${n}_line") hago run -i . tries/Line.hgo
  DATABASE_URL=$(at "${n}_away") tries/away.sh | grep -v 'tried again'
}
counter() {
  cd examples/giftcards
  DATABASE_URL=$(at "${n}_till") hago run -i . tries/Till.hgo
  DATABASE_URL=$(at "${n}_money") hago run -i . tries/Money.hgo
}
portal() {
  [ -d ../vef ] || return 0
  (cd ../vef && go build -o "$tmp/bin/vef" ./cmd/vef)
  cd examples/giftcards
  export SECRET=0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef DATABASE_URL=$(at "${n}_demo")
  hago build Demo.hgo -o "$tmp/demo"
  "$tmp/demo"
  vef web portal -i . -base / -o web
  hago build Server.hgo -o "$tmp/server"
  port=${PORT:-18190}
  "$tmp/server" all "$port" >"$tmp/log" 2>&1 &
  echo $! >"$tmp/pid"
  for _ in $(seq 100); do curl -sfo /dev/null "http://localhost:$port/" && break; sleep 0.1; done
  hago run -i . tries/Web.hgo "http://localhost:$port"
  if [ -n "${PLAYWRIGHT:-}" ] || [ -d ../../node_modules/playwright ]; then
    node tries/portal.cjs "http://localhost:$port"
    node tries/portal-money.cjs "http://localhost:$port"
    node tries/portal-staff.cjs "http://localhost:$port"
    node tries/portal-products.cjs "http://localhost:$port"
  fi
}
failed=
running=()
for part in ${PARTS:-flows applications jobs_ counter portal}; do
  # not in an if or an ||, where a command that fails would not end it
  (set -euo pipefail; $part) >"$tmp/$part.out" 2>&1 &
  running+=("$part $!")
done
for one in "${running[@]}"; do
  read -r part pid <<<"$one"
  if wait "$pid"; then echo "== ${part%_}"; else echo "== ${part%_} FAILED"; failed=yes; fi
  cat "$tmp/$part.out"
done
[ -z "$failed" ]
echo "== all is well"
