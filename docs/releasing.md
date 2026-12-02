# Releasing, and checking a release

## For someone installing

A release (a GitHub release for a tag like `v0.32.0`) holds, for linux/amd64 and linux/arm64:

| File | What it is |
|---|---|
| `offgrid-vX.Y.Z-linux-ARCH.tar.gz` | the program, `LICENSE`, `README.md` and the operations docs |
| `offgrid_X.Y.Z_ARCH.deb` | the same program as a Debian package (installs `/usr/bin/offgrid` and docs; starts nothing) |
| `SHA256SUMS` | the SHA-256 of every file above |
| `SHA256SUMS.sigstore.json` | a signature on `SHA256SUMS` (cosign, keyless) |
| `*.spdx.json` | a software bill of materials for each file (SPDX, made by syft) |

### Check it before you run it

```bash
# 1. download the file you want, SHA256SUMS and SHA256SUMS.sigstore.json into one folder, then:
scripts/verify-release.sh DIR vX.Y.Z
```

The script checks that your files match `SHA256SUMS`, that `SHA256SUMS` was signed by this repository's release workflow for that tag (the signature is in the public Sigstore log, and there is no private key to steal), and, if you have the `gh` tool, the GitHub build-provenance attestation. By hand:

```bash
sha256sum -c --ignore-missing SHA256SUMS
cosign verify-blob SHA256SUMS --bundle SHA256SUMS.sigstore.json \
  --certificate-identity-regexp '^https://github.com/Rebira678/Offgrid-AI/\.github/workflows/release\.yml@refs/tags/v.*$' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
gh attestation verify offgrid-vX.Y.Z-linux-amd64.tar.gz --repo Rebira678/Offgrid-AI
```

What this proves: the file is the one the release workflow produced from that tag, and nobody changed it afterwards. What it does not prove: that the source is free of mistakes or malice. Read the source or trust the project.

### Is there a newer version?

```bash
offgrid update check
```

It asks the release server for the latest version and tells you. It never downloads or installs anything, never runs unless you run it, and sends no version or machine details (the request carries a fixed name, `offgrid-update-check`, and nothing else). There is no automatic check, on purpose: an offline-first tool must not phone home. To upgrade, verify and install the new release yourself. The first start on the new version makes a safety copy of your database before it migrates anything; see [running a node](operations.md).

### Install the .deb

```bash
sudo dpkg -i offgrid_X.Y.Z_amd64.deb
offgrid version
```

It needs glibc 2.35 or newer (Ubuntu 22.04+, Debian 12+). It does not start a service or create a user. To run a node as a service, use `offgrid init` (see [running a node](operations.md)).

## For the maintainer

Cut a release:

```bash
git tag -a v0.32.0 -m "v0.32.0" && git push origin v0.32.0
```

`.github/workflows/release.yml` then runs three jobs. **test** runs the tests. **release** installs the arm64 cross compiler, cosign and syft, runs GoReleaser (`.goreleaser.yaml`) to build, package, checksum, make the SBOMs and sign `SHA256SUMS`, checks that the binary reports the tag's version, and records build provenance. **reproduce** rebuilds amd64 from the tag on a fresh machine and compares the bytes with the published archive; it fails if they differ.

Locally, without publishing anything:

```bash
goreleaser release --snapshot --clean --skip=sbom,sign
scripts/repro-check.sh                          # two builds, different paths: identical bytes?
sudo scripts/deb-smoke.sh dist/offgrid_*_amd64.deb VERSION    # in a container or VM: it installs the package
```

### Pinned on purpose

Every action in `.github/workflows` is pinned to a commit, and GoReleaser and cosign to exact versions: a moved tag cannot change what runs in the release. A test fails if one is not. To update one: look up the commit for the new tag (`git ls-remote https://github.com/OWNER/REPO 'refs/tags/vX.Y.Z*'`; for an annotated tag use the `^{}` line), change the SHA and the comment together.

### What "reproducible" means here

Two builds of the same tree, at different paths, on the same machine type with the same Go version and C compiler, give the same bytes (`-trimpath`, a fixed version stamp, no build timestamp). Measured for linux/amd64. It does not hold across different compiler versions, and it has not been measured for arm64.

### If a release goes wrong

Never move or delete a published tag. Publish a new patch version, and mark the bad release as a pre-release or delete the release page (not the tag) with a note saying why.
