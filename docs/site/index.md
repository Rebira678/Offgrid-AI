# Offgrid

An agent runtime for places where the network comes and goes. Tasks are logged, changed and reviewed on each device with no connection; when two devices meet, their edits merge to the same result on both. A small local model understands plain-language requests, and harder ones wait in a durable queue until a connection or a bigger machine is available.

## Status, plainly

Built and tested on one machine with simulated network faults. **Not yet run for a week by a real person on real devices.** Each page says what has and has not been tried. The [product spec](../product-spec.md) lists what "works" has to mean, and [the architecture](../../ARCHITECTURE.md) pairs every guarantee with the test that enforces it.

## Where to go

| If you want to... | Read |
|---|---|
| Get it running | [Install](install.md) |
| See two devices sync, in about 30 minutes | [Quickstart](quickstart.md) |
| Understand the words used everywhere | [Concepts](concepts.md) |
| Know what it protects and what it does not | [Security model](security.md) |
| Back up, restore, upgrade, run as a service | [Running a node](../operations.md) |
| Watch it and know when something is wrong | [Observability](../observability.md) and the [runbook](../runbook.md) |
| Something is wrong now | [Troubleshooting](troubleshooting.md) |
| Build on it | [HTTP API](../api/README.md) |

## About these docs

They live in the repository next to the code. The commands in the quickstart are run by the test suite, so if a flag is renamed the build fails until the page is fixed. Every link between pages is checked in CI (links to other websites are not). Spot something wrong? Open an issue or send a fix: [CONTRIBUTING](../../CONTRIBUTING.md).
