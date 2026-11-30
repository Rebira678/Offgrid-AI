# Observability

What the node tells you, and what each number means. For what to do when an alert fires, see [runbook.md](runbook.md).

## Quick start

```
offgrid sync run -db $OFFGRID_DB -peer https://HOST:PORT ...    # leaves DB.sync/ status files as it goes
offgrid metrics serve -db $OFFGRID_DB                           # http://127.0.0.1:9464, this machine only
curl -s http://127.0.0.1:9464/metrics
curl -s http://127.0.0.1:9464/readyz
offgrid health -db $OFFGRID_DB                                  # exit 1 if an alert is firing
offgrid metrics slo -db $OFFGRID_DB                             # the service levels in one page
```

Add `-pprof 127.0.0.1:6060` to `metrics serve` to get the Go profiler on its own port. It is off by default.

## Service levels and where to see them

| Service level (`docs/product-spec.md`) | Metric | Note |
|---|---|---|
| Convergence | `offgrid_store_ops`, `offgrid_store_state_fingerprint` | Two nodes with equal ops and equal fingerprint agree. The fingerprint is the first 48 bits of the task-view hash. |
| Catching up | `offgrid_sync_last_success_age_seconds`, `offgrid_sync_last_round_seconds`, `offgrid_sync_ops_total` | Per peer. The round time is the last round, not a distribution. |
| Upgrades | `offgrid_store_schema_version`, `offgrid_store_latest_schema_version` | Equal when migrated. |
| Memory | `offgrid_process_resident_bytes` | Only the process serving metrics, and only on Linux. |
| Durability, Offline use, Joining, Integrity | none | Shown by crash tests, flow tests, a trial and `store verify`. A scrape cannot prove them, and we do not pretend it can. |

## Series

Every series is listed by `offgrid metrics print`. Families: `offgrid_build_info`, `offgrid_up`, `offgrid_store_*`, `offgrid_tasks{status}`, `offgrid_queue_*`, `offgrid_sync_*{peer}`, `offgrid_disk_*{volume}`, `offgrid_blob_*`, `offgrid_clock_*`, `offgrid_process_*`, `offgrid_alert_active{alert,severity}`.

Labels can only take these values: status (`open`, `in_progress`, `done`, `queued`, `running`, `dead`), volume (`db`, `blobs`), direction (`pulled`, `pushed`), class (`none`, `offline`, `unreachable`, `timeout`, `auth`, `refused`, `other`), alert (the names in the runbook), and peer (`host:port`, at most 16). A test feeds the exporter task text, a hostile peer file and 50 tasks and checks that none of it appears and the series count does not grow.

## Prometheus

`deploy/prometheus/offgrid-alerts.yml` is generated (`offgrid metrics rules`) and watches `offgrid_alert_active`. Prometheus must reach the loopback port itself (run it on the same machine, or put an authenticated proxy in front; Offgrid does not authenticate this port).

## Logs

`offgrid/internal/telemetry.NewLogger` writes JSON with the keys `time`, `level`, `msg` plus only: component, event, peer, class, alert, count, pulled, pushed, ms, state, version, code. Anything else is dropped. The sync commands still print their human lines on stdout as before; moving them onto this logger is not done.
