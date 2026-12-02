# Day 57: Release engineering

**Roadmap:** GoReleaser, cosign signatures, an SBOM, provenance, `.deb` and tarballs for amd64 and arm64, and an update check that only notifies. Done when a release can be verified by a stranger.

## What was built

- `.goreleaser.yaml`: builds (cgo; arm64 cross-compiled), tar.gz and .deb for amd64 and arm64, `SHA256SUMS`, SPDX SBOMs, a keyless cosign signature on the checksums.
- `.github/workflows/release.yml` rewritten: test, release (GoReleaser, version check, build provenance), reproduce (rebuild the tag and compare bytes). Permissions: read by default; write and OIDC only on the release job.
- Every action in every workflow pinned to a commit SHA (looked up from the real repositories), and a test that fails on one that is not. `ci.yml` gains a `repro` job.
- `scripts/repro-check.sh`, `scripts/verify-release.sh` (checksums, cosign, gh attestation), `scripts/deb-smoke.sh`.
- `offgrid update check` (`internal/update`): tells you if a newer release exists; nothing else.
- `docs/releasing.md` (for installers and the maintainer), ADR 022, a Releases page on the docs site, the install page updated.

## Evidence

- Reproducibility: two builds at different paths gave the identical SHA-256. `--against` with a tampered archive fails.
- `verify-release.sh` refuses a tampered file and a missing signature (tested).
- `deb-smoke.sh` ran on a hand-built package: installs, reports the right version, creates a database, makes a backup, runs `health`, removes cleanly; it fails on a package with a service file and on a wrong version. (It found that this sandbox's disk is 91% full, so `health` rightly reports `disk_nearly_full`; the script accepts exit 1.)
- Update check: 12 mutants, one survivor (status code) killed with new cases; a test makes sure no other code path can call it; it leaves no files.
- Tests on the configuration: pins, permissions, files named exist, scripts executable, package installs no service.

## Honest limits

- **Nothing in GoReleaser, cosign, syft or the workflow has run.** They could not be installed in the sandbox. Expect to fix small things on the first tag. Do the first release as a pre-release tag (`v0.32.0-rc1`) and read the logs.
- **arm64 was never built or run.** The cross-link may fail or the binary may misbehave on a device.
- **The `.deb` from GoReleaser was never inspected;** only a hand-made one of the same layout.
- The verify script's signer identity pattern assumes GitHub's current OIDC issuer and the workflow path; check it with a real release.
- The update check reads GitHub's "latest release" document; if the repository is private it will get a 404 and say it could not check.
- Reproducible means: same machine type, Go and compiler. Not across versions.

## Your part

1. Merge `case "update"` into `main.go` (the other two cases from Day 55 are already there if you merged them): `case "update": return cmdUpdate(args[1:], stdout, stderr)`, and a usage line.
2. `ci.yml`, all workflows, and `docs/adr/README.md`, `docs/site/site.json`, `docs/site/install.md` are overwritten: check against local edits. The workflows had their action references replaced by SHAs.
3. Replace the placeholder maintainer address in `.goreleaser.yaml` (`offgrid@invalid.example`) and check the repository owner and name (`Rebira678/Offgrid-AI`).
4. Push a pre-release tag (`git tag -a v0.32.0-rc1 -m rc1 && git push origin v0.32.0-rc1`), watch all three jobs, then run `scripts/verify-release.sh` on what it published, and `sudo scripts/deb-smoke.sh` on the `.deb` in a container.
5. Copy the arm64 tarball to a real arm64 machine (a Pi 4/5 or a cloud VM) and run `offgrid version` and `offgrid doctor`.
6. Run `govulncheck` (the workflow exists) before the first real tag.
