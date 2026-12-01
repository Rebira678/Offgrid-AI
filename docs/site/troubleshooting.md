# Troubleshooting

Start with these two commands. They change nothing.

```bash
offgrid doctor -db $OFFGRID_DB       # is this machine fit to run a node
offgrid health -db $OFFGRID_DB       # is any alert firing, and which runbook section to read
```

If you need to ask for help, `offgrid diag -db $OFFGRID_DB` writes a bundle of counts and versions that contains no task text, names, keys or hook URLs. Unzip it and look before you send it.

## Symptoms

| You see | Likely cause | What to do |
|---|---|---|
| An error saying the database file does not exist | A mistyped path. This is on purpose: a typo must not make a new, empty replica | Fix `-db`, or add `-create` if you really want a new one |
| `sync once` fails and `health` says `sync_stalled` | The peer is down, unreachable, or refusing us | [sync_stalled](../runbook.md#sync_stalled) |
| Sync worked, then stopped after a device was added or removed | The membership changed, or this device was revoked | [sync_stalled](../runbook.md#sync_stalled), class `auth` |
| Dates look like 1970, and TLS sync fails | No battery clock | [battery_clock_missing](../runbook.md#battery_clock_missing) |
| Edits are made but "newest" times look wrong | A clock is off | [clock_skew](../runbook.md#clock_skew) |
| Writes fail, or attachments are refused | Disk full | [disk_nearly_full](../runbook.md#disk_nearly_full) and [blob_store_nearly_full](../runbook.md#blob_store_nearly_full) |
| Requests to the model wait and wait | The queue is not being drained, or the model server is down | [queue_backed_up](../runbook.md#queue_backed_up) |
| A job shows as dead | It used up its retries | [queue_dead_jobs](../runbook.md#queue_dead_jobs) |
| The database cannot be opened | Wrong path, a stuck writer, or damage | [store_unreadable](../runbook.md#store_unreadable) |
| After an upgrade something looks wrong | The upgrade made a copy first | Restore it: see [running a node](../operations.md) |

## Two replicas disagree

Compare `offgrid store info` on each: if the "ops in the log" and the "state hash" are equal, they agree. If the ops differ, sync again (`offgrid sync once`). If the ops are equal and the hashes are not, stop and report it with a `diag` bundle from each: that is a bug in Offgrid, not something you did.

## Last resort

Never delete the database or `DB.blobs/` by hand. Restore from a backup instead: the old files are moved aside, not removed, so a bad restore can be undone.
