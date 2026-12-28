# next.sh BASES N RUN...: leaves the runs (lif-1, laravel-2...) ready for session N; the first copies the base
set -e
B=/home/sawa/.cache/lif-bench; J=/var/home/sawa/workspace/Ragnagrok/lif/bench/agents; bases=$B/$1; n=$2; shift 2
for r in "$@"; do d=$B/runs/$r; db=dev_$(echo $r | tr - _)
  if [ $n = 1 ]; then
    mkdir -p $B/runs; [ ! -e $d ] || { echo "$d is there"; exit 1; }
    cp -r $bases/base-${r%-*} $d; cp $J/SPEC-1.md $d/SPEC.md; cp $J/task-1.md $d/TASK.md
    podman exec lif-bench-pg psql -qU postgres -c "create database $db"
    sed -i "s#@DATABASE@#postgres://postgres:bench@127.0.0.1:55440/$db#" $d/README.md
    [ ! -f $d/.env ] || sed -i "s#^DATABASE_URL=.*#DATABASE_URL=postgres://postgres:bench@127.0.0.1:55440/$db#" $d/.env
    git -C $d init -q
  else
    git -C $d add -A; git -C $d commit -q --allow-empty -m "Session $((n-1))"
    cp $J/SPEC-$n.md $d/CHANGES.md; cp $J/task-$n.md $d/TASK.md
  fi
  git -C $d add -A; git -C $d commit -q --allow-empty -m "Asked for session $n"
done
