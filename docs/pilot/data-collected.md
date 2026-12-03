# What data is collected

Short answer: **none is sent anywhere.** Offgrid has no telemetry, no analytics and no account. Nothing leaves your device unless you send it.

This page says what exists on your device, what the program writes about itself, and what is in the one thing you may choose to send us (the support bundle).

## On your device, always

| What | Where | Holds |
|---|---|---|
| Your data | `YOUR.db` (SQLite) and `YOUR.db.blobs/` | tasks, notes, attachments, and the log of every change, signed by the device that made it |
| Your device key | `~/.config/offgrid/device.key` | a private key that signs your changes. Mode 0600. Never shown, never sent |
| Sync status | `YOUR.db.sync/` | per peer: address (host and port), counts, times, the kind of last error |
| Backups | wherever you make them | a copy of the database and attachments |

## What the program says about itself, locally

`offgrid metrics print` and the `metrics serve` endpoint (loopback only) show counts, sizes, times and alert states. They cannot contain task text: labels can only take fixed words, and a test plants text and checks that none appears. Logs use fixed keys and clip values.

## `offgrid update check`

Asks the release server for the latest version number. The request carries a fixed name (`offgrid-update-check`) and nothing else: no version, no machine details, no identifier. It runs only when you run it. Your IP address is visible to the server, as it is for any web request.

## The support bundle (`offgrid diag`), only if you send it

- Program version, Go version, operating system and CPU type.
- Database: schema version, number of ops, number of tasks by status, number of devices, sizes of the files, the state hash (a fingerprint of the task view, which cannot be turned back into text).
- The results of `offgrid doctor`: clock, disk space, ports, with your home and data folder names replaced.
- Names of environment variables that start with `OFFGRID_` (never their values).
- For key and secret files: name, size and permissions. Never their contents.
- For webhooks: how many, and how many send text. Never the addresses.

It does not contain: task titles or notes, attachment names or bytes, member names, keys, hook addresses, or your IP address.

## How we know that

`internal/diag` is built from fields that cannot hold text, and a test builds a database full of recognisable secrets and text and checks the bundle for every one. That is evidence, not proof: read the bundle yourself before you send it.

## If this changes

If a future version collects anything more, it will be off by default, named here first, and described in the release notes. The rule for the project: nothing leaves the device unless a person asks for it.
