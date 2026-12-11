#!/usr/bin/env bash
# Fails if a tracked file holds what this public repository must not: a secret, a tracker id, a private address or a
# cloud account id. Usage: scripts/leak-check.sh (from anywhere in the checkout)
set -euo pipefail
cd "$(git rev-parse --show-toplevel)"
names=(
  "API key"
  "AWS access key id"
  "private key"
  "GitHub token"
  "tracker id"
  "private IPv4 address"
  "12-digit account id"
)
patterns=(
  'sk-[A-Za-z0-9_-]{20,}'
  'AKIA[0-9A-Z]{16}'
  'BEGIN [A-Z ]*PRIVATE KEY-----'
  'gh[pousr]_[A-Za-z0-9]{30,}|github_pat_[A-Za-z0-9_]{20,}'
  '(^|[^A-Za-z0-9])FD-[0-9]{2,}'
  '(^|[^0-9.])(10\.[0-9]{1,3}|172\.(1[6-9]|2[0-9]|3[01])|192\.168)\.[0-9]{1,3}\.[0-9]{1,3}([^0-9]|$)'
  '(^|[^0-9A-Za-z])[0-9]{12}([^0-9A-Za-z]|$)'
)
# conformance/wire/jcs-numbers.json is generated doubles, whose digits look like account ids.
files=$(git ls-files | grep -v -E '^(go\.sum|scripts/leak-check\.sh|conformance/wire/jcs-numbers\.json)$|package-lock\.json$|\.(png|jpg|ico|woff2?)$' || true)
found=0
for i in "${!patterns[@]}"; do
  list=$files
  if [ "${names[$i]}" = "API key" ]; then
    # conformance/state4 and state5 are generated logs, whose base64url signatures can read as such a key's prefix.
    list=$(echo "$files" | grep -v -E '^conformance/state[45]/' || true)
  fi
  if hits=$(echo "$list" | xargs grep -n -E -- "${patterns[$i]}" 2>/dev/null); then
    echo "leak check, ${names[$i]}:"
    echo "$hits" | cut -c1-200
    found=1
  fi
done
if [ "$found" = 1 ]; then exit 1; fi
echo "leak check: nothing found in $(echo "$files" | wc -l | tr -d ' ') tracked files"
