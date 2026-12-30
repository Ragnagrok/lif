#!/usr/bin/env bash
# Makes the image giftcards:TAG. It wants hago and vef (or VEF, where its program is) on the PATH, and docker.
#   deploy/build.sh TAG
set -euo pipefail
tag=${1:?which tag, as deploy/build.sh 2027-01-15}
cd "$(dirname "$0")/.."
out=deploy/out
mkdir -p "$out/web"
CGO_ENABLED=0 hago build Server.hgo -o "$out/server"
"${VEF:-vef}" web portal -i . -base / -o web
cp -r web/. "$out/web/"
docker build -q -t "giftcards:$tag" deploy
