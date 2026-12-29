# Module 4: Releases and docs (C7, C8)

**Files:** `.goreleaser.yaml`, `.github/workflows/release.yml`, `.github/workflows/ci.yml`, `release/` (new), `.gitignore`, `docs/plan/v0.1.md`, `README.md`

A tag such as `v0.1.0` builds specpin for macOS, Linux and Windows, amd64 and arm64 each, and publishes the six archives with checksums in a repo that holds only releases. `release/` has that repo's README and its two install scripts.

**Prepared, not published.** No tag, no release and no repo is made here.

**Done when:** a local snapshot builds six archives whose `specpin version` shows the snapshot's version, and CI is green on all three systems.

## Different from the guide

- **The install script makes its folder if needed.** New Macs don't have `/usr/local/bin`.
- **The install script says what went wrong** when the checksum doesn't match, and installs nothing.
- **`goreleaser check` is a CI job of its own**, so it runs once and not for every Go version.
- **`dist/` is ignored by git.** A local snapshot writes there.
