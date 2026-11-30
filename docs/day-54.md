# Day 54: operations, init, backup/restore, upgrade safety

**Done when:** a stranger can set up a node, back it up, lose it and restore it, and upgrade it without losing data.

**What is done and what is not.** Built and tested in this repository, including backing up a node while it is being written to and restoring it to the same state hash. **Not done:** nobody has run it on a real device or after a real power loss; the container image has not been built (no Docker daemon here; the entrypoint script was run against a real binary and works); the systemd units pass `systemd-analyze verify` but have not run as a service; and "a stranger can do it" is unproven until a stranger tries.

## Try it

```bash
offgrid init                                  # key, database, membership, env file, unit files
offgrid backup create -db "$OFFGRID_DB"       # verified; -keep 14 prunes older ones
offgrid backup list   -db "$OFFGRID_DB"
offgrid backup restore -from DB.backups/backup-... -db "$OFFGRID_DB" -force
offgrid diag -db "$OFFGRID_DB"                # a support bundle with no task text and no secrets
```

Runbook: `docs/operations.md`. Decision: `docs/adr/020-operations-backup-restore-upgrade-safety.md`.

## Wiring (yours)

In `cmd/offgrid/main.go`, three cases and usage lines (plus `api` from Day 53 and `phone` from Day 52 if not yet merged):

```go
case "backup": return cmdBackup(args[1:], stdout, stderr)
case "init":   return cmdInit(args[1:], stdin, stdout, stderr)
case "diag":   return cmdDiag(args[1:], stdout, stderr)
```

## Tests, and what they cover

- **Backup:** whole and verified, state hash equal to the live one, modes 0600/0700, never overwrites, no `.partial` left, a backup taken while another goroutine writes still verifies, a cancelled backup leaves nothing, a stale `.partial` is replaced, a damaged attachment is left out and named, and fourteen kinds of damage to a backup (byte flipped, truncated, files missing, manifest edited, blob changed or removed, counts lying, a text file passed as a database) are each refused.
- **Restore:** reproduces the state hash and the attachments; refuses to replace without `-force`; keeps the old database and it still opens; refuses a database another process holds; puts the old database back if the restored one does not replay; refuses a backup from a newer program; warns when other replicas are in the log.
- **Upgrade safety:** a safety copy before every schema change (tested from schemas 1, 3, 4, 7), none when there is nothing to lose, and no upgrade if the copy cannot be made (the database stays at the old schema).
- **Golden databases:** one per schema version 1 to 8; each upgrades to the same task view hash with all ops, a valid chain and summary, and still accepts a write. A test fails if a migration has no golden file. This found a real bug during the build: schema 1 has no `meta` table, and the safety copy refused to upgrade it.
- **CLI:** the backup round trip, `-keep` pruning (never pre-upgrade copies or strangers), `init` (modes, contents, one admin, second run changes nothing, prompts, refusals, a damaged key is never replaced), the unit files through `systemd-analyze verify`, and the support bundle grep.
- **Mutations:** deliberate bugs in the backup, restore, upgrade, init and bundle code; all caught except the equivalent ones below.

## Honest limits

- **Same-disk backups are not disaster recovery.** Copy `DB.backups` and `device.key` off the machine yourself.
- **Restore keeps the node's identity.** If it has peers, sync before writing, or the logs can fork. Restore tells you; it does not stop you.
- **Pre-upgrade copies accumulate** until you delete them.
- **Goldens are synthesised from the migration list**, except the real Day 30 file.
- **A full disk blocks an upgrade.** That is the point, but it means a Pi at 99% needs space freed first.
- **The relay image is unbuilt.** The Dockerfile follows the working build and the tested entrypoint, and may need a fix on first build.
- **`init` does not install the units, make the TLS certificate or open a firewall port.**
- **Equivalent mutants left alone:** restore's own ops-count and view-hash comparisons (the replay `Verify` right before them already catches any difference); the same two checks inside a backup's scratch replay; `from == 0` in the upgrade guard (a database with a migrations table but no rows).

## Your part

1. Merge the three `case` lines into `cmd/offgrid/main.go`.
2. On the Pi and the laptop: `offgrid backup create`, then **restore it onto a different path** and compare `offgrid store verify`. Do it once for real, with attachments.
3. Pull the power during a backup (like Day 46) and check that the next `backup create` removes the `.partial` folder and the existing backups still verify.
4. Copy `DB.backups` to a second device and write down how.
5. Run `offgrid init` on a clean machine or VM, follow only the printed instructions, and tell me where you got stuck.
6. Build the relay image (`docker build -f deploy/relay/Dockerfile .`) and tell me if it fails.
7. Run `offgrid diag`, unzip it, read `report.json`, and tell me if anything in it surprises you.
