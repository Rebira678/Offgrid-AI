# Known issues and limits (beta)

Written from what is known on the day of the release candidate. Items from the 72-hour soak are added by the person who ran it; none are listed from guesses.

## Not yet proven

- **The 72-hour two-device soak.** The tooling is built and rehearsed for 150 seconds on one machine. The result of the real run goes in [pilot/soak-report.md](pilot/soak-report.md). Until it passes, the beta has no measured long-run claim.
- **Power loss on real hardware.** The kill -9 tests are not a pulled plug. The runbook asks for three pulls per device by hand.
- **arm64.** Built and run by nobody yet: the cross-compile is in the release pipeline and has never executed.
- **The release pipeline** produced pre-release `v1.0.0-beta.3` for `amd64` and `arm64` (tarballs, `.deb`, `SHA256SUMS`, keyless `cosign` signature, SBOMs, provenance, and `amd64` reproducibility); `arm64` runtime and final GA tags remain untested on real hardware.
- **Clock and network faults** in `chaos.sh` were dry-run and unit-tested, not exercised on a real machine.
- **No real user has used it yet.** The pilot guide is untested by anyone but its author.

## Security

- The bundled SQLite is 3.53.4 (via `go-sqlite3` `v1.14.49`); some fixes exist only in 3.54.0. The exposure is opening a database file you did not make. Do not restore a backup someone else made. See [security-review-day58.md](security-review-day58.md).
- No outside review or penetration test. Fuzzing is short (30 to 40 seconds per target before the beta).
- A device's database and key are readable by anyone with the disk. Encrypt the disk.

## Behaviour

- Task text never leaves a device except to the peers you pair; support bundles and metrics carry counts, never text.
- Webhooks and CSV import are `/v0`: they may change.
- Going back to an older version needs the pre-upgrade copy ([upgrading](upgrading.md)).
- The docs site checks internal links only.

## How to report one

[pilot/report-a-bug.md](pilot/report-a-bug.md).
