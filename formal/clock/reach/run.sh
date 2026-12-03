#!/usr/bin/env bash
# reach/run.sh <config> <R_...>...: checks that the config reaches each path reach/Reach.tla names, by running it with
# that path's negation as its only invariant, which TLC must find violated. Uses check.sh's jar.
set -u
here=$(cd "$(dirname "$0")/.." && pwd); jar=$HOME/.cache/tlaplus/v1.7.4/tla2tools.jar
base=$1; shift
for r in "$@"; do
  d=$(mktemp -d); cp "$here/ClockDraw.tla" "$here/reach/Reach.tla" "$d/"
  sed -e 's/^SPECIFICATION Spec/SPECIFICATION Spec/' -e '/^INVARIANT/d' -e '/^PROPERTIES/d' "$here/$base.cfg" > "$d/r.cfg"
  echo "INVARIANT $r" >> "$d/r.cfg"
  out=$(cd "$d" && java -XX:+UseParallelGC -Xss16m -cp "$jar" tlc2.TLC -workers 6 -deadlock -cleanup -metadir "$d/st" -config r.cfg Reach.tla 2>&1)
  if echo "$out" | grep -q "Invariant $r is violated"; then
    n=$(echo "$out" | grep -c "^State [0-9]*:"); echo "reached $base $r ($n steps)"
  else echo "NOT REACHED $base $r: $(echo "$out" | grep -E "states generated|Error" | tail -2 | tr '\n' ' ')"; fi
  rm -rf "$d"
done
