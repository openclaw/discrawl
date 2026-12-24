---
summary: "Official Discrawl releases through the shared GitHub Actions pipeline"
---

# Releasing `discrawl`

`.github/workflows/release-unified.yml` is the only official release path. It calls a reviewed commit of `openclaw/release-workflows` from protected `main`, creates and freezes the annotated version tag, builds the exact GoReleaser matrix, signs and notarizes both thin macOS binaries as `org.openclaw.discrawl`, verifies the complete asset inventory independently on arm64 and Intel macOS, publishes `checksums.txt`, and waits for the `openclaw/homebrew-tap` handoff to succeed.

The public compatibility contract remains:

- `discrawl_VERSION_{darwin,linux}_{amd64,arm64}.tar.gz`
- `discrawl_VERSION_windows_{amd64,arm64}.zip`
- `checksums.txt`
- `CHANGELOG.md`, `LICENSE`, `README.md`, and `discrawl` inside every platform archive
- OpenClaw Foundation Team ID `FWJYW4S8P8` and code identifier `org.openclaw.discrawl`

The shared pipeline also publishes verifier control assets (`ASSET-INVENTORY.json`, `SIGNING-MANIFEST.json`, and `RELEASE-NOTES.md`).

## Dry run

After landing dependency or toolchain updates, verify the protected `main` head
with the current released version:

```sh
gh workflow run release-unified.yml --repo openclaw/discrawl --ref main -f version=X.Y.Z -f dry_run=true
```

This builds, signs, notarizes, and independently verifies the artifacts without
creating a tag or GitHub Release or updating Homebrew. Omitting `dry_run` retains
the normal publication behavior described below.

## Release

When refreshing dependencies, keep `modernc.org/libc` at the exact version
required by the selected `modernc.org/sqlite` module. SQLite v1.64.0 requires
libc v1.80.1. Upgrading libc independently bypasses the upstream compatibility
contract.

Prepare a dated changelog section and land it on protected `main`, then dispatch the workflow from that exact head:

```sh
gh workflow run release-unified.yml --repo openclaw/discrawl -f version=X.Y.Z
```

The shared workflow owns tag creation, signing, notarization, GitHub Release publication, and Homebrew handoff. Release operators never use local signing, notarization, App Store Connect, or tap credentials. On retries, an existing annotated version tag freezes the original release commit and is never moved.

Watch the exact run through publication and Homebrew handoff. The release is complete only when the GitHub Release contains the full asset set, both native macOS verification jobs pass, and the tap's `update-formula.yml` run is green. The workflow then opens the next `Unreleased` changelog PR.

## Local diagnostics

Local publishing is disabled. `make release` and the compatibility alias `make release-artifacts` refuse and print the official workflow command.

Use these credential-free or read-only diagnostics:

```sh
make check
make snapshot
make verify-release VERSION=vX.Y.Z ARTIFACT_DIR=/path/to/downloaded-assets
```

`make snapshot` builds without release credentials. `make verify-release` rechecks downloaded Darwin archives against `checksums.txt`, the stable Foundation designated requirement, hardened runtime, architecture, embedded version, and Apple's online notarization ticket.
