# asks for 60 redemptions, and again for each one that got no answer
for i in $(seq 1 60); do n=0; until ./spike ask $1 $i >/dev/null 2>err.txt; do n=$((n+1)); [ $n -gt 30 ] && { echo gave up; cat err.txt; exit 1; }; done; tries=$((tries+n+1)); done; echo "$1: 60 redemptions asked for, $tries requests"
