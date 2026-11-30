# Running a node: install, back up, restore, upgrade, ask for help

## Set up

```bash
offgrid init                # asks three questions; Enter takes each default
offgrid init -yes -dir /var/lib/offgrid -label "North site" -profile light   # no questions
```

It makes the data folder (mode 700), this device's key, the database with this device as first admin, an `offgrid.env` file and systemd unit files in `DIR/systemd/`. It never replaces anything that exists, so running it again is safe. It does **not** install the units: read the comments in them, then `sudo cp` them yourself.

**Back up `device.key` somewhere private.** It is the node's identity. Losing it means the node gets a new identity and an admin must enroll it again.

## Back up

```bash
offgrid backup create -db "$OFFGRID_DB"            # DB.backups/backup-<time>/
offgrid backup create -db "$OFFGRID_DB" -keep 14   # and delete older backup-* beyond the newest 14
offgrid backup list   -db "$OFFGRID_DB"
offgrid backup verify DIR
```

A backup is a folder: `offgrid.db` (a consistent copy taken while the node runs), `manifest.json`, and `blobs/` (the attachment files). It is built as `DIR.partial` and renamed into place only when finished and checked, so a folder with a final name is whole. The check is SQLite's integrity check, the task-view hash, and (unless `-quick`) a replay of the whole log in a scratch database. A damaged attachment is left out of the backup, named on stderr, and makes the command exit 1.

`offgrid-backup.timer` runs `backup create -keep 14` daily at about 03:30.

**A backup next to the database does not survive losing the disk.** Copy `DB.backups` (and `device.key`) to another device: `rsync -a DB.backups/ other:/safe/`. Nothing here does that for you.

## Restore

Stop everything that uses the database (`systemctl stop offgrid-node`, any `sync`, `web`, `phone`, `hub`), then:

```bash
offgrid backup restore -from DB.backups/backup-20261129T033000Z -db "$OFFGRID_DB" -force
```

It verifies the backup first, moves the current database aside to `DB.before-restore-<time>/` (never deletes it), puts the backup's file in place atomically, restores the attachments, then opens the result and checks that the log replays to the backup's task-view hash. If that check fails it puts the old database back. A database another process holds is refused.

**If this node has peers, sync before you write.** The backup is older than the node's last day. Other devices may hold ops that this node made after the backup. If you add or change anything first, the node reuses sequence numbers that a peer already has, and the two logs disagree. Restore says so when the log shows more than one replica. After restoring, run a sync with a peer and only then work.

Restoring on a new machine: copy `device.key` too, so the node is the same device it was. (Restoring under a different key has not been tried.)

## Upgrading

Install the new program and start it. If the new version changes the database's schema, the first open writes a verified copy to `DB.backups/pre-upgrade-vA-to-vB-<time>/` **before** it changes anything, and refuses to upgrade if it cannot (a full disk, for instance: free space and try again). A new database, one already current, or one with no ops needs none. These copies hold the database only (migrations do not touch attachments) and are never deleted automatically; delete old ones yourself once you are happy.

To go back: stop, `offgrid backup restore -from DB.backups/pre-upgrade-... -db DB -force`, and install the old program. Upgrade all devices together (see the sync docs): a half-upgraded group is not a tested state.

Every schema version that has ever shipped has a golden database in `internal/store/sqlstore/testdata/golden/`. A test opens each with the current program and requires the same task view, hash for hash, and that nothing is lost. Adding a migration without adding its golden file fails the build.

## Run as a service

`DIR/systemd/offgrid-node.service` runs `offgrid phone serve` with the hardening systemd offers (no new privileges, read-only system, private tmp, only the data folder writable, umask 077). `offgrid-backup.service` + `.timer` do the daily backup. `systemctl stop` sends SIGTERM and the program closes cleanly.

## The relay in a container

```bash
docker build -f deploy/relay/Dockerfile -t offgrid-relay .
docker run -d --name relay --restart unless-stopped -p 8443:8443 -v offgrid-relay:/data offgrid-relay
docker logs relay      # shows the hub's device ID, which sites need as -peer-device
```

It runs as an unprivileged user, keeps everything in `/data`, makes its key on first start, and has a health check. Back up the volume.

## Asking for help

```bash
offgrid diag -db "$OFFGRID_DB"       # writes offgrid-diag-<time>.zip
```

The bundle has versions, the doctor's findings and counts (tasks by status, ops, notes, attachments, members). It has no titles, sites, notes, attachment names, member names, keys, session secrets, webhook URLs or environment values. That is by construction (the store's report type has no field that can hold such text) and a test checks a bundle made from a database full of recognisable text and secrets. Unzip it and read `report.json` before you send it if you like.
