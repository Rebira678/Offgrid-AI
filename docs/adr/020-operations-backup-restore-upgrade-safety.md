# ADR 020: Backups are verified folders; restore never deletes; upgrades copy first; support bundles are counts, not text

**Status:** accepted, 2026-11-29 (Day 54). Built and tested here. **Never run on a real device, never run through a real power loss, and the container image has never been built** (no Docker daemon where this was made).

## Context

Until now the only way to keep a copy was to copy the file, which can capture a database mid-write, forgets the attachment files, and says nothing about whether the copy works. Upgrades changed the database in place, so a bad migration meant lost data. A person asking for help had to describe their setup by hand or paste things that might contain their tasks.

## Decisions

1. **A backup is a folder** (`offgrid.db`, `manifest.json`, `blobs/`), taken with SQLite's `VACUUM INTO` (one transaction, so a consistent snapshot while the node keeps writing). It is built in `NAME.partial`, fsynced, and renamed, so a folder with a final name is whole.
2. **A backup is checked before it is announced:** SQLite's integrity check, the task-view hash, the file's SHA-256 recorded in the manifest, and (default) a full `Verify` replay of a scratch copy. A backup that was not replayed says so in its manifest.
3. **Attachments are copied by content hash and verified while copying.** A blob whose bytes no longer match its name is left out, listed in the manifest and on stderr, and the command exits 1. One bad file does not stop the rest being saved.
4. **Restore verifies first, never deletes, swaps atomically, and checks after.** The replaced database moves to `DB.before-restore-<time>/`. After the swap the result is opened and replayed; on failure the old database is put back. A database held by another process is refused (a write-lock probe).
5. **Restore keeps this node's identity, so it warns about peers.** A restored node can reuse sequence numbers a peer already has if it writes before syncing. We do not block that (a node with no peers is the common case and has nothing to fork); we say so loudly when the log shows other replicas.
6. **An upgrade copies first.** Opening a database whose schema is older than the program's, and which has ops, writes a verified `pre-upgrade-vA-to-vB-<time>` copy before the first migration, and refuses to migrate if it cannot. The copy is database-only (migrations do not touch attachments) and is never pruned automatically.
7. **Golden databases for every schema version, enforced.** A test opens each with today's program and requires the same view hash and no lost ops; another fails the build if a migration has no golden file. They are generated from the migration list, not by the old programs (except the Day 30 file, which is real), so they prove each table layout upgrades without loss and cannot prove anything about data an old program wrote that the migration list does not describe.
8. **`offgrid init` builds on what exists and replaces nothing.** It writes unit files but does not install them: putting files in `/etc/systemd` is the owner's decision.
9. **Support bundles are built from a type that cannot hold text.** `sqlstore.StoreDiag` has counts, versions and short ids; the environment is listed by name only; key and hook files by size and mode. A test greps a bundle made from a database full of recognisable text and secrets.

## Rejected

- **Copying the `.db` file (plus `-wal`).** Not consistent against a writer, and no check.
- **Incremental backups.** The log is append-only, so they are possible, but the database is small (see the growth numbers) and a full verified copy is simpler to trust.
- **Automatic off-device copies.** Needs credentials and a destination Offgrid cannot choose. Documented as a manual step instead, and called out as the gap it is.
- **Restoring under a fresh node identity.** It would avoid the fork, but needs a new device key and an admin to enroll it: a bigger operation than "get my data back". Revisit after a real restore with peers has happened.
- **Pruning pre-upgrade copies automatically.** They exist for the day something goes wrong with an upgrade; a clock-based delete could remove the one needed.

## What it costs

A backup replay reads the whole log (seconds for the sizes we have; use `-quick` on a very large one). The pre-upgrade copy needs free space about the size of the database. Backups next to the database give no protection against losing the disk.

## What would change it

A real restore on a node with peers that forks anyway (then identity-changing restore becomes necessary); a database large enough that `VACUUM INTO` blocks writers too long (then an online backup with page-by-page copying); a user who needs scheduled off-device copies (then a destination setting).
