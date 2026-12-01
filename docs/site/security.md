# Security model

This is the short version. The full analysis, with every threat marked mitigated, planned or accepted, is the [threat model](../threat-model.md). To report a vulnerability, read [SECURITY.md](../../SECURITY.md).

## What it protects

- **That the log has not been altered.** Each op is signed by the device that made it and chained to the one before; `offgrid store verify` names the first bad op.
- **That only enrolled devices sync.** Sync between members is TLS 1.3 with a certificate on both sides, each side checking the other's key against the membership log. A revoked or never-enrolled device fails the handshake.
- **That a phone sees only what its owner may.** The phone app needs a one-time pairing and then a signed session, and the node re-checks the phone is still enrolled on every request.
- **That support and monitoring do not leak your tasks.** Metrics and support bundles are built from counts and fixed words, and tests grep them for planted task text.

## What it does not protect

- **Secrecy from whoever runs a relay.** Ops are *signed, not encrypted*. A relay sees the contents it carries.
- **A stolen, unlocked device or a copied database file.** Anyone with the file can read it. Use disk encryption.
- **The shared-key sync mode.** It authenticates "one of us", not which device, and the traffic is not encrypted. It is deprecated, and meant only for a trusted network while trying things out.
- **The metrics and profiler ports.** They listen on this machine only and have no login. Anyone who can reach them on the machine can read counts.
- **A device whose clock is far wrong,** which can stamp edits from the wrong time (the log still stays in a consistent order).

## What you do

1. Use a membership with per-device keys, not the shared key (see [running a node](../operations.md)).
2. Revoke a lost device from an admin the day you notice.
3. Turn on full-disk encryption on every device.
4. Back up (`offgrid backup create`) onto a different volume, and test a restore once.
5. Keep the relay's operator someone you trust with the contents, or do not use a relay.

None of this has been reviewed by an outside security professional. It has been attacked only by its own tests and fuzzers.
