# Changelog

> Note: This document is a template, filled in at release.

Format: [Keep a Changelog](https://keepachangelog.com). Versions: the beta label promises upgrades and fixes, not completeness. What is frozen is in [docs/freeze.md](docs/freeze.md).

## [1.0.0-beta.1] - {{RELEASE_DATE}}

The first beta: an offline-first agent runtime that keeps your tasks as a signed, hash-chained log on each device and syncs devices that you pair, with no server of anyone else's in the middle.

### What it does
- A local agent runtime on Ollama with a task store in SQLite (one file per device).
- Replicas converge by an op log and CRDT rules with a hybrid logical clock; two devices that saw the same ops hold the same state hash.
- Every op is chained and signed by the device that wrote it; membership and revocation decide whose ops are accepted; sync runs over mutual TLS.
- A hub, attachments (blobs), a phone web app, a stable `/v1` HTTP API, webhooks and CSV (both `/v0`).
- Operations: backup and restore with verification, safe upgrades (a verified copy first), a support bundle with counts and no text, metrics, health, alerts and a runbook.

### What is promised from here
- A database written by this beta opens in every later build; shipped migrations never change.
- The sync wire format changes only with a protocol bump and a clear "upgrade" message to the older peer.
- `/v1` only grows.
- See [upgrading](docs/upgrading.md) and [known issues](docs/known-issues.md).

### Not in this beta
- No claim of long-run reliability beyond the soak result in the [write-up](docs/public-beta-writeup.md).
- Webhooks and CSV import may change.
- No outside security review.
