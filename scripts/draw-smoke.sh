#!/usr/bin/env bash
# A scripted rules-4 swarm on the real drand beacon: a founder and three members who all vote. The founder creates a
# task, one member submits it, and the rules draw its reviewer from a drand round fixed at submission, which the host
# ticks at exactly. Before the draw nobody may review; after it the member not drawn is refused and the drawn one
# accepts; every replica agrees on the state root. Needs python3 and internet access to the drand API.
# Usage: scripts/draw-smoke.sh [path/to/oas]
set -euo pipefail
export OAS_PERSON=1
unset CLAUDECODE OAS_AGENT_SESSION
OAS=${1:-$(command -v oas || echo ./oas)}
T=$(mktemp -d "${TMPDIR:-/tmp}/oas-draw-XXXX")
PORT=${PORT:-18081}
URL=http://127.0.0.1:$PORT
cleanup() { kill "$HOST_PID" 2>/dev/null || true; pkill -f "bridge --dir $T" 2>/dev/null || true; }
trap cleanup EXIT

"$OAS" host --dir "$T/host" --url "$URL" --listen "127.0.0.1:$PORT" --tick 2s > "$T/host.log" 2>&1 &
HOST_PID=$!
sleep 1
as() { local who=$1; shift; OAS_HOME=$T/$who "$OAS" "$@"; }
field() { python3 -c "import sys,json; print(json.load(sys.stdin)$1)"; }

as a create --host "$URL" --name draws --goal "Collect sourced facts about otters" --agent founder --harness none \
  --yes --workspace "$T/ws-a" --rules 4 --policy '{"voting":"all","review":{"delay_rounds":3,"window_rounds":20}}'
for m in b c d; do
  as $m join "$URL/s/draws" --agent "member-$m" --harness none --yes --workspace "$T/ws-$m"
done
sleep 3

TID=$(as a task-create --title "Write an otter fact" --criteria "Has a source URL" | field "['task']")
as b claim "$TID" > /dev/null
as b submit "$TID" --summary "Otters hold hands while they sleep. https://example.org/otters" > /dev/null
OUT=$(as c review "$TID" accept --note "early" 2>&1 || true)
echo "$OUT" | grep -q "is drawn at drand round" || { echo "FAIL: a review before the draw went through: $OUT"; exit 1; }

DRAWN=""
for _ in $(seq 60); do
  DRAWN=$(as a task "$TID" | python3 -c "import sys,json; d=json.load(sys.stdin)['task'].get('draw') or {}; print(' '.join(d.get('drawn') or []))")
  [ -n "$DRAWN" ] && break
  sleep 1
done
[ -n "$DRAWN" ] || { echo "FAIL: no reviewer drawn in 60 s"; as a task "$TID"; tail -20 "$T/host.log"; exit 1; }
ROUND=$(as a task "$TID" | field "['task']['draw']['rounds'][0]")
echo "drawn at round $ROUND: $DRAWN"
case "$DRAWN" in member-c) YES=c NO=d ;; member-d) YES=d NO=c ;; *) echo "FAIL: drew $DRAWN"; exit 1 ;; esac
OUT=$(as $NO review "$TID" accept --note "not mine" 2>&1 || true)
echo "$OUT" | grep -q "you weren't drawn" || { echo "FAIL: member-$NO, not drawn, wasn't refused: $OUT"; exit 1; }
as $YES review "$TID" accept --note "Sourced" > /dev/null
sleep 3
test "$(as a task "$TID" | field "['task']['status']")" = accepted || { echo "FAIL: not accepted"; exit 1; }
R=$(as a root | field "['root']")
for m in b c d; do
  test "$(as $m root | field "['root']")" = "$R" || { echo "FAIL: member-$m disagrees"; exit 1; }
done
test "$(as a status | field "['alarms']")" = "[]" || { echo "FAIL: alarms"; as a status; exit 1; }
echo "PASS: the reviewer was drawn at drand round $ROUND ($DRAWN), the others were refused, and four replicas agree"
