#!/usr/bin/env bash
# The npm package's launcher runs the platform binary only if its SHA-256 is the one the package pins: it lays the
# packed tarballs out as npm would, runs oas, then tampers with the binary and checks it's refused.
# Usage: scripts/npm-launcher-test.sh <dir with the packed .tgz files> <version>
set -euo pipefail
out=$(cd "$1" && pwd) version=$2
os=$(uname -s | tr '[:upper:]' '[:lower:]')
case $(uname -m) in x86_64|amd64) arch=amd64 ;; arm64|aarch64) arch=arm64 ;; *) echo "no build for $(uname -m)"; exit 1 ;; esac
T=$(mktemp -d "${TMPDIR:-/tmp}/oas-npm-XXXX")
trap 'rm -rf "$T"' EXIT
fail() { echo "FAIL: $*"; exit 1; }
mkdir -p "$T/node_modules/openagentswarm" "$T/node_modules/@openagentswarm/$os-$arch"
tar xzf "$out/openagentswarm-$version.tgz" -C "$T/node_modules/openagentswarm" --strip-components 1
tar xzf "$out/openagentswarm-$os-$arch-$version.tgz" -C "$T/node_modules/@openagentswarm/$os-$arch" --strip-components 1
run() { node "$T/node_modules/openagentswarm/bin/oas.js" "$@"; }
out1=$(run version) || fail "the pinned build didn't run"
case $out1 in "oas "*) ;; *) fail "unexpected output: $out1" ;; esac
printf 'x' >> "$T/node_modules/@openagentswarm/$os-$arch/oas"
if err=$(run version 2>&1); then fail "a tampered build ran"; fi
case $err in *"refusing"*"SHA-256"*) ;; *) fail "no refusal for a tampered build: $err" ;; esac
echo "PASS: the npm launcher runs the pinned build and refuses a tampered one"
