# ADR 022: Release engineering

**Status:** accepted, 2026-12-01 (Day 57). **Written, not run.** GoReleaser, cosign, syft and the GitHub workflow could not be installed or run in the build sandbox (no route to their dependencies). What *was* run here: the reproducibility check, the update check, the smoke test for the `.deb` layout (on a hand-built package), the verify script's failure paths, and tests of the configuration text. The first real tag is the first real test of everything else.

## Decisions

1. **One tool, GoReleaser, driven by `.goreleaser.yaml`.** It builds, archives, packages, checksums, makes SBOMs and signs.
2. **cgo is cross-compiled, not built on two kinds of machine.** SQLite needs cgo. arm64 is built on the amd64 Ubuntu 22.04 runner with `gcc-aarch64-linux-gnu`, so both binaries link glibc 2.35. The earlier workflow built each architecture on its own runner; that was simpler but meant two toolchains and no single file describing the release. **Risk:** a cross-linked arm64 binary has not been run on arm64 by us. Run it on a real arm64 device before announcing arm64 support.
3. **Only the checksum file is signed**, with cosign keyless (identity: this repository's release workflow, recorded in the public log). The checksums cover every other file, so one signature covers all. No private key exists to lose.
4. **SBOMs are SPDX, made by syft,** one per archive and package.
5. **Provenance is GitHub's build attestation** of `SHA256SUMS`.
6. **Everything in CI is pinned.** Actions to a commit SHA with a version comment, GoReleaser and cosign to exact versions. A test fails on a tag-pinned action. The cost is that updates are manual.
7. **The package installs files and starts nothing.** No service, no user, no config. A node needs certificates before it can start, so `offgrid init` writes the unit files for the person who has them.
8. **Reproducibility is measured, claimed narrowly, and checked twice:** `scripts/repro-check.sh` in CI on every push, and a `reproduce` job after each release that rebuilds the tag and compares the bytes with the published archive.
9. **The update check only tells.** `offgrid update check` is the only code that asks for a version. It never runs on its own, never downloads, sends a fixed user agent and nothing else, accepts only https (or loopback for tests), refuses to follow a redirect to plain http, reads at most 1 MiB, ignores drafts and pre-releases, and prints only a version and an https link. A test fails if any other code path calls it.

## Measured

Two builds of the same tree, copied to different paths, with the release flags: byte-identical, SHA-256 `8500ca88...` (linux/amd64, Go 1.24.7, gcc 13.3). A one-byte change in the archive makes the `--against` comparison fail.

## Not measured

- Anything GoReleaser, cosign, syft or the workflow does.
- arm64: not built, not run, not measured for reproducibility.
- Reproducibility across different Go or gcc versions. It will not hold, and the claim does not include it.
- The `.deb` GoReleaser makes (the smoke test ran on a hand-made package of the same layout).

## Rejected

- **A signing key in a repository secret.** A key can leak; keyless ties the signature to the workflow's identity.
- **Auto-update.** An offline-first tool that fetches and replaces itself is a supply-chain risk and a surprise on a fieldwork laptop.
- **Background update checks.** The tool must not call out unasked.
- **Building arm64 only under emulation.** Slow, and no more trustworthy than cross compiling.

## What would change it

A real arm64 build that cannot be reproduced; GitHub changing how keyless identities look (the verify script's identity pattern would need updating); a user who needs a package repository (apt) rather than files.
