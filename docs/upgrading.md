# Upgrading Offgrid

## One device

1. Stop it (`offgrid` processes, `sync serve`, the hub).
2. Install the new version (package or binary).
3. Start it. If the database is older than the program, it writes a verified copy, `pre-upgrade-vA-to-vB-<time>`, **before** the first change, and refuses to migrate if it cannot. Then it migrates each step in its own transaction and rebuilds the derived view if needed.
4. Check: `offgrid store verify` (the log's hash chain and signatures) and `offgrid health`.

The copy needs free space about the size of the database and is never deleted for you. Delete it yourself once you are happy.

## Going back

A database that has been migrated is **not** opened by an older program: it says the schema is newer and stops. To go back, restore the pre-upgrade copy (`offgrid backup restore`), which loses what was written after the upgrade on that device. Peers still hold those ops: sync again after the restore and they return.

## Two devices on different versions

Sync checks protocol numbers first. A peer that is too old gets an "upgrade required" answer naming which side to upgrade; nothing is half-applied. Within the same protocol number the formats are the same (that is what the [freeze](freeze.md) pins). Upgrade the device that was told to.

## Before you upgrade a device that matters

- Run `offgrid backup create` and `offgrid backup verify` on it.
- Do one device first, sync it with a second, run `offgrid store verify` on both.

## What has been tested, and what has not

Tested: opening one golden database per schema version (1 to latest) with the current program, same view hash, no lost ops; the real Day 30 database; the pre-upgrade copy; refusal when it cannot copy.

Not tested: an upgrade performed on a long-lived real device; going back after a partial failure at power loss in the middle of a migration (each migration is one transaction, and the kill-9 test covers writes, not migrations).
