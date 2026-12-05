# Offgrid 1.0.0-beta: what it is, what we measured, what we did not

Offgrid keeps your tasks on your own devices and syncs the devices you pair, with no account and no server of anyone else's. An AI agent runs locally on Ollama. This post is the beta announcement with numbers and limits. Where a number is missing, that means we did not measure it.

## What a beta means here

A beta promises **upgrades and fixes**, not completeness. Your database from this beta will open in every later build. The sync format changes only with a version bump and a message telling the older device to upgrade. The `/v1` API only grows. The three promises are pinned by tests: [the freeze](freeze.md).

## What we measured

All numbers below are from our own machines, with the dates and hardware stated. None come from a user's device yet.

**Writes and sync** (AMD Ryzen 5 PRO 5650U laptop, 12 threads, ext4, median of 3 runs on 2026-10-30; every write is on disk when it returns, `synchronous=FULL`):

| What | Result |
|---|---|
| Durable writes, one at a time | about 1,000 per second |
| Rebuild the view from a 10,000-op log | 0.66 s |
| A new device catching up 10,000 ops over localhost HTTP | 0.89 s, 21 requests |
| 10 new ops on a 10,000-op log | 9 ms, 2 requests |
| Memory, whole process, 10,000 ops | about 27 MiB resident |

"Over localhost" measures the protocol, signing and storage, not a WiFi link.

**Release check** (the 2-vCPU Xeon cloud container, 2026-12-03): one authenticated sync exchange about 0.63 ms without the network; 16 concurrent writers about 6,100 appends per second. All eight performance budgets held. The budgets are 2 to 10 times what we measured, so they catch a real loss, not noise.

**Correctness checks:** property tests of the merge rules, six fuzz targets (30 to 40 seconds each; short), golden databases for every schema version, a kill -9 test, and a race-detector run of the whole suite.

