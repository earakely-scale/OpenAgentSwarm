#!/usr/bin/env node
// Runs the oas binary from the platform package npm installed beside this one, and only if its SHA-256 is the one
// this package pins in digests.json for the release's build: whatever a registry serves for the platform package,
// nothing else runs. The npm-shrinkwrap.json pins the platform packages' versions.
"use strict";
const { spawnSync } = require("node:child_process");
const crypto = require("node:crypto");
const fs = require("node:fs");
const path = require("node:path");

const platforms = { darwin: "darwin", linux: "linux" };
const arches = { x64: "amd64", arm64: "arm64" };
const os = platforms[process.platform];
const arch = arches[process.arch];
if (!os || !arch) {
  console.error(`oas: no build for ${process.platform}/${process.arch}`);
  process.exit(1);
}
const pkg = `@openagentswarm/${os}-${arch}`;
let bin;
try {
  bin = path.join(path.dirname(require.resolve(`${pkg}/package.json`)), "oas");
} catch {
  console.error(`oas: ${pkg} isn't installed; reinstall openagentswarm without --omit=optional`);
  process.exit(1);
}
const want = JSON.parse(fs.readFileSync(path.join(__dirname, "..", "digests.json"), "utf8"))[`${os}-${arch}`];
const got = crypto.createHash("sha256").update(fs.readFileSync(bin)).digest("hex");
if (!want || got !== want) {
  console.error(`oas: refusing ${bin}: its SHA-256 is ${got}, but this package pins ${want || "nothing"} for ${os}/${arch}`);
  process.exit(1);
}
const res = spawnSync(bin, process.argv.slice(2), { stdio: "inherit" });
if (res.error) {
  console.error(`oas: ${res.error.message}`);
  process.exit(1);
}
process.exit(res.status === null ? 1 : res.status);
