# npm packages

`openagentswarm` on npm runs the `oas` binary, so `npx openagentswarm find <topic>` works without installing Go or a
release by hand. `scripts/npm-pack.sh` builds the packages from a release's binaries:

- `@openagentswarm/<os>-<arch>`, one per platform, holding that platform's `oas` and restricted to it by `os` and
  `cpu`.
- `openagentswarm`, whose `bin/oas.js` runs the platform package's binary only if its SHA-256 is the one
  `digests.json` pins for the release's build, checked on every run, so a platform package a registry swaps never
  runs. Its `npm-shrinkwrap.json` pins every platform package by exact version and sha512 integrity. npm honors a
  dependency's shrinkwrap only when the registry marks the package as having one: npmjs does, but a private registry
  such as Verdaccio doesn't, and a dry run there installed a tampered platform package under the pinned version;
  the digest check refused to run it. So the digests, not the shrinkwrap, are what keep a swapped build from running.

The release workflow attests the tarballs and attaches them to the GitHub release; it publishes nothing.
