# sync.sh NAME: a new directory of bases, /home/sawa/.cache/lif-bench/NAME, from what the repositories have now
set -e
B=/home/sawa/.cache/lif-bench; L=/var/home/sawa/workspace/Ragnagrok/lif; H=/var/home/sawa/workspace/Ragnagrok/hago; N=$B/$1
mkdir "$N" "$N/lif"; mkdir -p $B/bin; cp "$(cd $H && cabal list-bin -v0 exe:hago)" $B/bin/hago; cp $B/laravel/laravel $B/bin/laravel
# Líf as go get would leave it: what has a go.mod of its own is not of the module
cp -r $L/AGENTS.md $L/README.md $L/doc.go $L/go.mod $L/go.sum $L/Lif $L/pg $L/safe $L/clock "$N/lif/"
mkdir "$N/base-lif"; cp $L/template/*.hgo $L/template/hago_packages.go $L/template/go.* $L/template/.gitignore "$N/base-lif/"
cp $L/AGENTS.md "$N/base-lif/"; cp $H/AGENTS.md "$N/base-lif/HAGO.md"; echo '@AGENTS.md' > "$N/base-lif/CLAUDE.md"
sed -i "s#=> ../#=> $N/lif#" "$N/base-lif/go.mod"
sed -i 's#\[Hago\](https://github.com/Ragnagrok/hago/blob/main/AGENTS.md)#[Hago](HAGO.md)#; s#\[template\](template) is an application#This directory is an application#' "$N/base-lif/AGENTS.md"
cp $L/bench/agents/base/README-lif.md "$N/base-lif/README.md"; cp $L/bench/agents/base/run-lif "$N/base-lif/run"
# Laravel's, without the packages of the page
mkdir "$N/base-laravel"; (cd $B/base-laravel && tar cf - --exclude=./node_modules .) | (cd "$N/base-laravel" && tar xf -)
cp $L/bench/agents/base/README-laravel.md "$N/base-laravel/README.md"; cp $L/bench/agents/base/run-laravel "$N/base-laravel/run"
