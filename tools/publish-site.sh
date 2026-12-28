#!/usr/bin/env bash
# Copies Líf's page to the website, hago.ragnagrok.com, which lives in the
# Ragnagrok/ragnagrok-web monorepo (apps/hago-book):
#
#   tools/publish-site.sh ../ragnagrok-web
#
#   docs/site.md    ->  content/lif.md
#   docs/icon.svg   ->  public/lif.svg
#
# Its Spanish is content/es/lif.md there. Then build and commit there.
set -euo pipefail
web=$(cd "${1:?usage: tools/publish-site.sh PATH-TO-RAGNAGROK-WEB}" && pwd)
cd "$(dirname "$0")/.."
app="$web/apps/hago-book"
[ -d "$app" ] || { echo "no apps/hago-book in $web" >&2; exit 1; }
cp docs/site.md "$app/content/lif.md"
cp docs/icon.svg "$app/public/lif.svg"
echo "copied lif.md to $app"
