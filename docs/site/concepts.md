# Concepts

**Node, replica.** One copy of the data on one device, with its own ID. Every device you use is a replica. There is no main copy.

**The log.** Everything that happens is recorded as an *op* in an append-only log in a SQLite file (`offgrid.db`). The task list you see is a *view* computed from the log, and can be rebuilt from it (`offgrid store rebuild`). Because the log only grows, nothing is overwritten, and an edited log is detectable (`offgrid store verify`).

**Sync.** Two replicas swap the ops the other lacks. Ops are applied in a fixed order, so both end with the same view whatever the order they arrived in. It is safe to sync twice, or to be cut off halfway: you just sync again. `offgrid sync once` does one exchange, `sync run` repeats it and backs off while the peer is away.

**Merge and conflicts.** Two edits to the same field of the same task made apart are resolved the same way on every replica (the later hybrid-clock stamp wins), and the loser is not thrown away: the task is flagged so a person can look. A person's edit beats a suggestion from the model.

**Hybrid logical clock (HLC).** Each op carries a stamp made from the wall clock plus a counter, and a replica that sees a later stamp moves its own clock past it. This keeps order right when one device's clock is a few minutes off, so a slow phone does not lose edits it made later. It cannot fix a clock that is years wrong; see `clock_skew` and `battery_clock_missing` in the [runbook](../runbook.md).

**Membership.** A group starts with one admin (`offgrid store found`). Others join with a one-time invite and are given a role. Members sign their ops, and an admin can revoke a device. Sync between members uses mutual TLS, so a device that is not enrolled, or is revoked, cannot connect.

**The queue.** Requests that need a bigger model, or a connection, are saved in a durable job queue and retried with backoff. `offgrid queue stats` shows it.

**Tiers.** Tier 0 is plain rules (microseconds). Tier 1 is a small local model for what the rules do not understand. A model's output is only ever a *suggestion* until a person accepts it.

**Attachments.** Photos and files are stored by content hash next to the database (`DB.blobs/`) and sync by hash. Their names and bytes never go into metrics or support bundles.

For the guarantees and the tests that check them: [Architecture](../../ARCHITECTURE.md).
