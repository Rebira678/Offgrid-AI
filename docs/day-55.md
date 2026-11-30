# Day 55: Observability

**Done when (roadmap):** `curl` shows every SLO number; a deliberately broken sync trips the alert in the runbook.

## What was built

- `internal/telemetry`: hand-written Prometheus text (gauges, counters, no histograms), closed label sets with a 32-series cap, a collector over a read-only database open (`sqlstore.ReadStatsFile`) with a 5 s cache, seven alerts with thresholds, a fixed-key `slog` logger, and per-peer sync status files.
- `/metrics`, `/healthz`, `/readyz` via `offgrid metrics serve` (loopback only; `-pprof` on a different port).
- `offgrid metrics print|slo|rules`, `offgrid health` (exit 1 when an alert fires).
- `sync run` and `sync once` leave status files in `DB.sync/`.
- `docs/runbook.md` (one section per alert), `docs/observability.md`, `deploy/prometheus/offgrid-alerts.yml` (generated), ADR 021.

## Alerts

`sync_stalled`, `queue_backed_up`, `queue_dead_jobs`, `clock_skew`, `battery_clock_missing`, `disk_nearly_full`, `blob_store_nearly_full`, `store_unreadable`.

## Evidence

- Tests: exposition read by a strict parser; a fuzz of the builder; hostile task text and hostile peer files never reach `/metrics`; every alert has a firing case and a nearby healthy case; headings in the runbook match alerts both ways; the rules file equals the generator; the CLI test makes a sync fail, sees `FIRING sync_stalled` with its runbook anchor, then syncs a good peer; the profiler is not on the metrics port and the metrics port is not off-machine.
- Mutation tests: 28 mutants on the new code; the survivors found (series cap tested against its own constant, logger groups, status-file validation and size limit) got tests and now die. One mutant (the first-write check in the recorder) was redundant code and was removed.

## Honest limits

- Never scraped by a real Prometheus; checked with a reader I wrote.
- Memory is only the process serving metrics.
- Integrity and durability cannot be seen in a scrape.
- A peer you stopped syncing with alerts until you delete `DB.sync/<peer>.json`.
- The recovery in the broken-sync test uses a second healthy peer; a single peer recovering is covered by the recorder unit test, not end to end.
- Loopback endpoints have no authentication.
- The sync commands' own output is not yet on the structured logger.
