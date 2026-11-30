# Runbook

One section per alert. Each alert is a name that appears in three places: `offgrid health` (exit code 1), the metric `offgrid_alert_active{alert="NAME"}`, and the heading below. Thresholds are the defaults in `internal/telemetry/alerts.go`; `offgrid health` has flags to change some of them.

## overview

Look first:

```
offgrid health -db $OFFGRID_DB          # which alerts are firing, and the section to read
offgrid metrics slo -db $OFFGRID_DB     # the numbers behind each service level
curl -s http://127.0.0.1:9464/metrics   # the same numbers, if `offgrid metrics serve` is running
```

How the numbers are produced: `offgrid metrics serve` reads the database **read-only**, so it never blocks a writer. Sync status comes from small files that `sync run` and `sync once` leave in `DB.sync/`. Nothing is sent anywhere; the endpoint answers on this machine only. To scrape it from another machine, put your own reverse proxy in front, with its own authentication. Offgrid has none on this port.

Two limits to keep in mind. The memory figure is for the process serving metrics, not for the other node processes. A peer that you stopped syncing on purpose keeps alerting until you delete its file in `DB.sync/`.

## sync_stalled

**Means:** a peer has not had a successful sync round for 15 minutes (or has never succeeded since its first attempt).

**Look:** `offgrid metrics slo` shows the peer and the class of its last error. Classes: `offline` (network cut or simulated partition), `unreachable` (cannot connect), `timeout`, `auth` (key or signature refused), `refused` (the peer answered with an error), `other`.

**Do:**
- `unreachable` or `timeout`: is the peer's `sync serve` running and is its address reachable from here (`curl -k https://HOST:PORT/`)?
- `auth`: the shared key, the device certificate, or the membership changed. Check `offgrid store members` on both sides and whether this device was revoked.
- `refused`: read the peer's log; the peer is up and said no.
- `offline`: the network is off. Edits are kept and go out when it returns; nothing is lost.
- If you stopped syncing with that peer on purpose, delete its file in `DB.sync/`.

**Clears** by itself after the next successful round. Writes are never blocked by this alert.

## queue_backed_up

**Means:** jobs are ready to run and no worker has taken them for 15 minutes, or 1000 or more jobs are waiting.

**Do:**
- Is a worker running? `offgrid drain` takes jobs; `offgrid queue stats` shows the counts.
- If the model server is down, jobs are retried with backoff; start it and the queue drains.
- A very long queue with a running worker means the machine is too slow for the load. Lower the intake or move work to a bigger machine.

## queue_dead_jobs

**Means:** at least one job used all its retries and stopped.

**Do:** `offgrid queue list -status dead` shows which. Fix the cause (a model that is missing, a bad input), then requeue with `offgrid queue retry ID`. Dead jobs are kept until you delete them.

## clock_skew

**Means:** the newest op in the log is stamped more than 5 minutes ahead of this machine's clock. Either this clock is behind, or another device had a clock that was ahead and its ops arrived here.

**Why it matters:** the hybrid clock keeps order correct even with skew, so nothing is lost or reordered. But new edits here are stamped from the log's time, not the wall clock, and "newest" times shown to people may look wrong.

**Do:** set this machine's clock right (`timedatectl`, or NTP on the site network). If the bad clock is another device, fix that device. The alert clears when this clock passes the newest stamp or the stamp is within 5 minutes.

## battery_clock_missing

**Means:** this machine's clock shows a date before 2026, which is what a board with a dead or missing real-time-clock battery shows after power loss (often 1970).

**Why it matters:** edits made now are stamped by the hybrid clock from the log's time, so ordering holds, but timestamps in reports and exports are wrong, and TLS certificates fail with "not yet valid", so mutual-TLS sync will fail too (you may also see `sync_stalled` with class `auth` or `refused`).

**Do:** set the date by hand (`sudo date -s`) or get NTP working, then replace the RTC battery. A machine that must work with no network and no battery clock cannot know the date; that is a hardware fix.

## disk_nearly_full

**Means:** the volume that holds the database has under 10% free, or under 256 MiB.

**Why it matters:** a full disk makes SQLite writes fail. Attachments are refused earlier (see `blob_store_nearly_full`), so the log keeps working a while longer, but not for long.

**Do:**
- Take a backup first if you can (`offgrid backup create`), onto a different volume.
- Free space: old backups in `DB.backups/`, old pre-upgrade copies `DB.pre-upgrade-*`, `DB.before-restore-*` folders that you have checked you do not need, logs.
- Do not delete `DB.blobs/` files by hand: attachments are referenced by the log.
- Move the data directory to a bigger volume, or add storage.

## blob_store_nearly_full

**Means:** the volume holding attachments has under 160 MiB free. New attachments are refused below 64 MiB.

**Do:** the same as `disk_nearly_full`. The phone's queued photos stay queued on the phone until there is room; they are not lost.

## store_unreadable

**Means:** the database could not be opened read-only (`missing`, `locked` or `other`).

**Do:**
- `missing`: the path is wrong (check `-db` and `$OFFGRID_DB`), or the file was moved. Do not "create" a new one next to it.
- `locked`: a long-running writer holds it; check for a stuck process.
- `other`: run `offgrid store verify -db FILE`. If the file is damaged, restore: `offgrid backup list`, `offgrid backup verify`, `offgrid backup restore` (the old file is moved aside, not deleted). After a restore, sync before writing; see `docs/operations.md`.
