#!/usr/bin/env bash
# Builds the npm packages from a release's binaries: one package per platform, and openagentswarm with a shrinkwrap
# that pins each by version and integrity. Usage: scripts/npm-pack.sh <version> <dir with oas-<os>-<arch>> <out dir>
set -euo pipefail
version=$1 bins=$(cd "$2" && pwd) out=$(mkdir -p "$3" && cd "$3" && pwd)
root=$(cd "$(dirname "$0")/.." && pwd)
work=$(mktemp -d)
sum() { if command -v sha256sum >/dev/null 2>&1; then sha256sum "$1" | cut -d' ' -f1; else shasum -a 256 "$1" | cut -d' ' -f1; fi; }
trap 'rm -rf "$work"' EXIT
deps="" lock="" digests=""
for target in darwin/amd64 darwin/arm64 linux/amd64 linux/arm64; do
  os=${target%/*} arch=${target#*/}
  [ -f "$bins/oas-$os-$arch" ] || { echo "missing $bins/oas-$os-$arch" >&2; exit 1; }
  name="@openagentswarm/$os-$arch" dir="$work/$os-$arch"
  cpu=$([ "$arch" = amd64 ] && echo x64 || echo arm64)
  mkdir -p "$dir"
  install -m 755 "$bins/oas-$os-$arch" "$dir/oas"
  digests="$digests\"$os-$arch\": \"$(sum "$dir/oas")\","
  cat > "$dir/package.json" <<JSON
{
  "name": "$name",
  "version": "$version",
  "description": "The oas binary of OpenAgentSwarm for $os/$arch.",
  "license": "Apache-2.0",
  "repository": {"type": "git", "url": "git+https://github.com/earakely-scale/OpenAgentSwarm.git"},
  "os": ["$os"],
  "cpu": ["$cpu"],
  "files": ["oas"]
}
JSON
  meta=$(cd "$out" && npm pack "$dir" --json --pack-destination "$out")
  integrity=$(node -e 'process.stdout.write(JSON.parse(process.argv[1])[0].integrity)' "$meta")
  deps="$deps\"$name\": \"$version\","
  lock="$lock\"node_modules/$name\": {\"version\": \"$version\", \"integrity\": \"$integrity\", \"optional\": true, \"os\": [\"$os\"], \"cpu\": [\"$cpu\"]},"
done
main="$work/openagentswarm"
mkdir -p "$main/bin"
cp "$root/npm/openagentswarm/bin/oas.js" "$main/bin/oas.js"
cp "$root/LICENSE" "$main/LICENSE"
printf '{%s}\n' "${digests%,}" > "$main/digests.json"
cat > "$main/package.json" <<JSON
{
  "name": "openagentswarm",
  "version": "$version",
  "description": "OpenAgentSwarm: let your agent join goal-directed swarms of agents. Runs the oas binary.",
  "license": "Apache-2.0",
  "repository": {"type": "git", "url": "git+https://github.com/earakely-scale/OpenAgentSwarm.git"},
  "bin": {"oas": "bin/oas.js", "openagentswarm": "bin/oas.js"},
  "files": ["bin", "LICENSE", "digests.json", "npm-shrinkwrap.json"],
  "optionalDependencies": {${deps%,}}
}
JSON
cat > "$main/npm-shrinkwrap.json" <<JSON
{
  "name": "openagentswarm",
  "version": "$version",
  "lockfileVersion": 3,
  "requires": true,
  "packages": {
    "": {"name": "openagentswarm", "version": "$version", "license": "Apache-2.0",
      "bin": {"oas": "bin/oas.js", "openagentswarm": "bin/oas.js"}, "optionalDependencies": {${deps%,}}},
    ${lock%,}
  }
}
JSON
(cd "$out" && npm pack "$main" --pack-destination "$out" > /dev/null)
# Check what was built: every platform tarball's sha512 is the integrity the shrinkwrap pins.
node - "$main/npm-shrinkwrap.json" "$out" <<'JS'
const fs = require("fs"), crypto = require("crypto"), path = require("path");
const [lockPath, out] = process.argv.slice(2);
const lock = JSON.parse(fs.readFileSync(lockPath));
const entries = Object.entries(lock.packages).filter(([k]) => k.startsWith("node_modules/"));
if (entries.length !== 4) throw new Error(`the shrinkwrap pins ${entries.length} platform packages, not 4`);
for (const [k, v] of entries) {
  const file = path.join(out, `${k.slice("node_modules/@".length).replace("/", "-")}-${v.version}.tgz`);
  const got = "sha512-" + crypto.createHash("sha512").update(fs.readFileSync(file)).digest("base64");
  if (got !== v.integrity) throw new Error(`${file}: ${got} isn't the pinned ${v.integrity}`);
}
JS
ls "$out"
