#!/usr/bin/env bash
# The signing program as people install it: a system user and a service of its own, a founder whose key it takes and
# whose bridge then signs through it, an entry the machine's administrator approves, and a key no one else has held.
# It installs to /opt/oas-signer with sudo and takes the service away after, so run it on a machine made for tests.
# Usage: scripts/signer-smoke.sh [path/to/oas]
set -euo pipefail
export OAS_PERSON=1
unset CLAUDECODE OAS_AGENT_SESSION
OAS=${1:-./oas}
OWNER="sudo /opt/oas-signer/oas-signer"
test ! -e /opt/oas-signer || { echo "FAIL: /opt/oas-signer is there already"; exit 1; }
T=$(mktemp -d "${TMPDIR:-/tmp}/oas-signer-XXXX")
PORT=${PORT:-18084}
cleanup() {
  kill "$HOST_PID" 2>/dev/null || true
  pkill -f "bridge --dir $T" 2>/dev/null || true
  sudo "$OAS" signer uninstall || true
  sudo rm -rf /opt/oas-signer
}
trap cleanup EXIT
"$OAS" host --dir "$T/host" --url "http://127.0.0.1:$PORT" --listen "127.0.0.1:$PORT" --tick 2s > "$T/host.log" 2>&1 &
HOST_PID=$!
sleep 1
a() { OAS_HOME=$T/a "$OAS" "$@"; }
field() { python3 -c "import sys,json; print(json.load(sys.stdin)$1)"; }
fail() { echo "FAIL: $1"; a status || true; exit 1; }

sudo "$OAS" signer install
sudo "$OAS" signer install > /dev/null # again, as an update does
a create --host "http://127.0.0.1:$PORT" --name signed --goal "Sign apart from the agent" --agent founder --harness none \
  --yes --workspace "$T/ws" --rules 4 --min-open-rounds 2 --max-open-rounds 60
DIR=$(dirname "$(ls "$T"/a/swarms/*/founder/config.json)")
FIRST=$(a status | field "['key']")
a signer give 2> "$T/running" && fail "gave the key of a running bridge"
a stop
a signer give
test ! -e "$DIR/agent.key" || fail "the folder still has the key"
a start
a post "signed by the program" > /dev/null
test "$(a status | field "['key']")" = "$FIRST" || fail "another key signs"

ls /opt/oas-signer/keys 2> /dev/null && fail "this user reads the keys"
rm -f /opt/oas-signer/run/s 2> /dev/null && fail "this user removes the socket"
cp "$OAS" /opt/oas-signer/oas-signer 2> /dev/null && fail "this user replaces the program"
/opt/oas-signer/oas-signer agents 2> /dev/null && fail "this user has the owner's commands"
$OWNER agents | grep -q "^founder of $(id -un) in oas1" || fail "the owner doesn't see the agent"

$OWNER rotate founder
for _ in $(seq 120); do
  KEY=$(a status | field "['key']")
  test "$KEY" = "$FIRST" || break
  sleep 1
done
test "$KEY" != "$FIRST" || fail "the bridge didn't rotate"
a post "signed by the new key" > /dev/null

# The service comes back by itself, and the bridge goes on.
sudo pkill -KILL -f '^/opt/oas-signer/oas-signer run'
for _ in $(seq 30); do a post "after the program died" > /dev/null 2>&1 && break; sleep 1; done
a post "and again" > /dev/null || fail "the program didn't come back"

a leave > "$T/leave" 2>&1 && fail "left without the owner"
ID=$(sed -n 's/.*oas-signer approve \([0-9a-f]*\).*/\1/p' "$T/leave")
test -n "$ID" || { cat "$T/leave"; fail "the refusal names no command"; }
$OWNER waiting | grep -q "^$ID  member.leave by founder" || fail "the owner doesn't see what waits"
echo n | $OWNER approve "$ID" > /dev/null
a leave > /dev/null 2>&1 && fail "left though the owner said no"
echo y | $OWNER approve "$ID"
a leave || fail "the approved leave isn't signed"
echo "The signing program holds the key, signs, rotates and asks its owner: ok"
