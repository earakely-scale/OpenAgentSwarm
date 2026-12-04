#!/usr/bin/env bash
# Model-checks ExitTakeover.tla and RelayCert.tla with TLC. Each config either passes or fails as recorded below;
# anything else fails this script. Needs Java (checked with 21) and curl. TLA2TOOLS names the jar (downloaded there and
# checked if missing); TLC_OUT keeps the logs; TLC_WORKERS sets TLC's workers (default auto). Name configs to run only
# those; exit-deep and both, the longest (about half an hour each), run only when named.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)

version=v1.7.4
url=https://github.com/tlaplus/tlaplus/releases/download/$version/tla2tools.jar
sha256=936a262061c914694dfd669a543be24573c45d5aa0ff20a8b96b23d01e050e88
jar=${TLA2TOOLS:-${XDG_CACHE_HOME:-$HOME/.cache}/tlaplus/$version/tla2tools.jar}

digest() { if command -v sha256sum > /dev/null; then sha256sum "$1"; else shasum -a 256 "$1"; fi | cut -d' ' -f1; }
if [ ! -f "$jar" ]; then
  mkdir -p "$(dirname "$jar")"
  curl -fsSL -o "$jar.part" "$url"
  mv "$jar.part" "$jar"
fi
if [ "$(digest "$jar")" != "$sha256" ]; then
  echo "$jar: sha256 $(digest "$jar"), want $sha256 (tla2tools $version)" >&2
  exit 1
fi

out=${TLC_OUT:-$(mktemp -d)}
mkdir -p "$out"

# config and what TLC must say: "pass", or the error it must report. Configs in deep run only when named.
expect=(
  "exit pass"
  "exit-deep pass"
  "move pass"
  "exit-safety pass"
  "move-safety pass"
  "race pass"
  "stuck pass"
  "both pass"
  "prefix-exit Temporal property TakeoverCompletes was violated"
  "prefix-move Temporal property TakeoverCompletes was violated"
  "race-prefix Invariant OneHostPerTenure is violated"
  "stuck-prefix Temporal property ExitCompletes was violated"
  "notice-prefix Temporal property NoticePosted was violated"
  "cert pass"
  "cert-live pass"
  "cert-wide pass"
  "cert-wide-live pass"
  "cert-prefix Invariant RelayCertified is violated"
  "cert-open Invariant RelayCertified is violated"
  "cert-skip Temporal property RelayFollows was violated"
  "cert-false-root Invariant OneHostPerTenure is violated"
)

deep=" exit-deep both "
# The cert* configs check RelayCert.tla, the relay following a rules-5 exit by its certificate; the rest ExitTakeover.tla.
spec() { case $1 in cert*) echo RelayCert.tla ;; *) echo ExitTakeover.tla ;; esac; }
# TLC 1.7 reports a broken temporal property without naming it. A config that expects one checks it alone, so its
# generic report is that property's.
liveness_violated() {
  local prop
  [[ $2 == "Temporal property "*" was violated" ]] || return 1
  prop=${2#Temporal property }; prop=${prop% was violated}
  grep -q 'Error: Temporal properties were violated.' "$3" || return 1
  [ "$(awk '/^PROPERT/{f=1; sub(/^PROPERT[A-Z]*/, "")} f && /^[A-Z_]+([ \t]|$)/ && !/^PROPERT/{f=0} f' "$here/$1.cfg" |
    tr -s ' \t\n' ' ' | sed 's/^ //; s/ $//')" = "$prop" ]
}

failed=0
for row in "${expect[@]}"; do
  cfg=${row%% *} want=${row#* }
  if [ $# -gt 0 ] && [[ " $* " != *" $cfg "* ]]; then continue; fi
  if [ $# -eq 0 ] && [[ $deep == *" $cfg "* ]]; then continue; fi
  log=$out/$cfg.log
  start=$(date +%s)
  (cd "$here" && java -XX:+UseParallelGC -Xss16m -cp "$jar" tlc2.TLC -workers "${TLC_WORKERS:-auto}" -deadlock \
    -cleanup -metadir "$out/$cfg.states" -config "$cfg.cfg" "$(spec "$cfg")") > "$log" 2>&1 || true
  secs=$(( $(date +%s) - start ))
  stats=$(grep -E 'states generated' "$log" | tail -1 || true)
  depth=$(grep -E 'depth of the complete state graph' "$log" | sed 's/.* is \([0-9]*\).*/depth \1/' || true)
  if [ "$want" = pass ]; then
    if grep -q 'Model checking completed. No error has been found.' "$log"; then
      echo "ok   $cfg: passes; $stats $depth (${secs}s)"
    else
      echo "FAIL $cfg: expected to pass; see $log"; failed=1
    fi
  elif grep -q "Error: $want" "$log" || liveness_violated "$cfg" "$want" "$log"; then
    echo "ok   $cfg: $want, as expected; $stats (${secs}s)"
  else
    echo "FAIL $cfg: expected \"$want\"; see $log"; failed=1
  fi
done
echo "logs: $out"
exit $failed
