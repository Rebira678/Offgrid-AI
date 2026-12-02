# Install

## What you need

- Linux (the only platform it has been run on). Ubuntu 22.04+ or Debian 12+ for the prebuilt binary (glibc 2.35 or newer). Nothing has been run on macOS or Windows.
- To build it yourself: Go 1.22+ and a C compiler, because SQLite is compiled in.
- No model is needed to try it. Without one, the rules still handle the common requests and say so for the rest.

## Option 1: build from source

```bash
sudo apt install -y build-essential golang
git clone https://github.com/Rebira678/Offgrid-AI.git offgrid && cd offgrid
make build && make test
./bin/offgrid version
```

## Option 2: a release

Tagged releases carry a tarball and a `.deb` for Linux amd64 and arm64, a `SHA256SUMS` file, a signature on it, and a software bill of materials for each file. Check before you run, then install:

```bash
scripts/verify-release.sh DIR vX.Y.Z          # checksums, signature, provenance
tar xzf offgrid-vX.Y.Z-linux-amd64.tar.gz && ./offgrid-vX.Y.Z-linux-amd64/offgrid version
# or: sudo dpkg -i offgrid_X.Y.Z_amd64.deb
```

What the checks prove and do not prove, and how to look for a newer version (`offgrid update check`, which only tells you), are in [Releases and verifying them](../releasing.md). Nothing here has been published yet: the release workflow has never run.

## Check the machine

```bash
offgrid doctor -db ./offgrid.db
```

It checks the clock, free disk, and that the ports are free, and changes nothing. A board with no battery clock is the usual surprise: see the `battery_clock_missing` section of the [runbook](../runbook.md#battery_clock_missing).

## Optional: a local model

```bash
curl -fsSL https://ollama.com/install.sh | sh && scripts/pull-models.sh
./bin/offgrid agent -seed
```

## Next

[Quickstart: a synced pair](quickstart.md), then [running a node](../operations.md) when you want it to stay up.
