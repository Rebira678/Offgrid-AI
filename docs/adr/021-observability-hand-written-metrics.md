# ADR 021: Metrics are written by hand, labels are closed sets, alerts are evaluated on the node, nothing leaves the device

**Status:** accepted, 2026-11-30 (Day 55). Built and tested here. **Never scraped by a real Prometheus, never run on a real device.** The exposition format is checked by a strict reader written for the tests, which is not the same as Prometheus's own parser.

## Context

The roadmap asks for a metrics endpoint, health and readiness endpoints, structured logs, and a runbook entry per alert. Two ways to get this wrong: a label that carries task text (a privacy leak) or grows with the data (a monitoring system that falls over), and an alert nobody knows how to answer.

## Decisions

1. **The text format is written by hand** (`internal/telemetry/prom.go`, about 200 lines): gauges and counters only. No client library, no dependency. There are **no histograms**: nothing here needs one yet (round time is a gauge of the last round). If a latency SLO needs percentiles, that is when to take the client library.
2. **Labels are closed.** Every label name has a rule: a fixed list of values (`status`, `state`, `volume`, `direction`, `severity`, `class`, `alert`) or a shape (`peer` is `host:port`, lower case, up to 64 characters; `version`). A value that breaks the rule drops the whole series and is counted in `offgrid_telemetry_dropped_series`. A family is capped at 32 series, and at most 16 peers are read. Task text, titles, notes, member names and error messages have no way in; the peer comes from a URL reduced to host and port, and an error is reduced to a class word.
3. **Alerts are evaluated on the node** and exposed as `offgrid_alert_active{alert=...}`. The Prometheus rule file is generated from the same table and only watches that gauge, so thresholds live in one place. A test fails if the rules file is stale, or if an alert has no `## name` section in `docs/runbook.md`, or the runbook has a section with no alert.
4. **Sync status is a file per peer** (`DB.sync/host_port.json`, mode 0600, written by `sync run` and `sync once`), because the sync loop and the metrics server are separate processes. Writes are throttled (on change, otherwise every 30 s) to spare flash storage. Monitoring failures never stop a sync.
5. **The database is read read-only** and the snapshot is cached for 5 seconds, so a scrape every second costs one read per 5 seconds and never blocks a writer. Blob counts come from a directory listing, not from reading files.
6. **`/healthz` does not touch the database** (liveness), `/readyz` does (can the data be read, is the schema the one this program expects, is the view caught up, is there disk).
7. **Logs are `log/slog` JSON with fixed keys.** A key outside the list is dropped, string values are clipped to 64 bytes, groups are not allowed.
8. **Nothing leaves the device.** The endpoint answers on loopback only. The profiler, when asked for (`-pprof`), listens on a different loopback port and never on the metrics port. Sending telemetry anywhere would be a new, opt-in, documented feature; none exists.

## Rejected

- **`prometheus/client_golang`.** A large dependency tree for two metric types.
- **Per-task or per-member metrics.** Unbounded and private by nature.
- **Putting thresholds in PromQL.** They would drift from the runbook text.
- **A shared in-memory registry across commands.** Would force the sync loop and the server into one process.

## What it costs

- The memory gauge covers only the process serving metrics.
- A peer you stopped syncing with keeps alerting until its file is removed.
- Integrity (`store verify`) is not run at scrape time; it is too slow for that. The `Integrity` and `Durability` service levels cannot be read from a scrape.
- The loopback endpoints have no authentication. Anyone who can reach that port on the machine can read counts.
- Clock alerts compare the log's newest stamp to this clock; they cannot tell which clock is wrong.

## What would change it

A need for latency percentiles; a fleet where per-node scraping is impractical (then design an opt-in push, with its own ADR); a second label that needs an open value set.
