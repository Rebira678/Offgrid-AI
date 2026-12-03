# Day 58: Security pass, pilot kit, the 72-hour chaos soak

**Roadmap:** a security pass (fuzz results, `govulncheck`, dependency review); start a 72-hour chaos soak on real devices; a pilot kit. Done when it has run 72 hours unattended with faults and passed, and the kit is ready.

## What was done here

- **Security pass:** six fuzz targets, 40 s each, no crashes; dependency review; secret scan; build toolchain check. Written up in [security-review-day58.md](security-review-day58.md). Two findings: the bundled SQLite (3.45.1) is old, and releases were set to build with an end-of-life Go. The second is fixed; the first needs you to run one command (go-sqlite3 v1.14.49, tested here against the whole suite).
- **Soak tooling:**
  - `offgrid sync verdict`: after the soak, checks that the replicas hold the same state, that **every write a device acknowledged is on both**, that each database passes its integrity check, that memory and goroutines did not grow, and that the hourly goroutine snapshots do not climb. Exits 0 only if all pass.
  - `scripts/real-device/chaos.sh`: kills (-9) and pauses the sync process, cuts the network, and optionally moves the clock; logs every fault with its time; always puts things back.
  - `scripts/real-device/soak.sh`: now writes a ledger of acknowledged writes, restarts a killed process (as a service manager would), and saves goroutine and heap snapshots every hour.
- **Pilot kit:** [pilot guide](pilot/guide.md), [how to report a bug](pilot/report-a-bug.md), [what data is collected](pilot/data-collected.md), the [72-hour procedure](pilot/soak-runbook.md) and a [soak report template](pilot/soak-report.md). The first three are on the docs site.
- **Release toolchain:** pinned to Go 1.24.7 in `release.yml` and the repro job, with a test.

## The rehearsal (this machine, 150 seconds, not the soak)

Two nodes on one machine, with the chaos script killing and pausing each one's sync process (`kill -9` and `SIGSTOP`), with hourly snapshots every 15 s. Result: **the two replicas ended with the same ops and the same state hash, and every acknowledged write was on both**. It also found three bugs, all fixed with tests that fail without the fix:

1. **`chaos.sh` killed itself.** The target pattern was an argument, so `pkill -f` matched the script's own command line: it paused or killed itself on the first fault. Now the target is an environment variable, and the script never signals itself or its parent.
2. **The verdict failed a healthy rehearsal** on a "memory climbing 4112% a day" extrapolation from 18 samples of cache filling (the same trap as Day 51). The verdict now keeps the trend check off for runs shorter than its window.
3. **The pprof growth rule was too lenient:** it compared the end with the median, which hides a slow climb. It now compares the end with the early steady level.

## What was NOT done, and cannot be done by me

- **The 72-hour soak on real devices.** I have no real devices. Nothing here proves the soak passes; the rehearsal proves the tooling works and shows nothing broke in 150 seconds.
- **Power pulls.** By hand, on real hardware: see the procedure.
- **Clock faults.** The `clock` fault is written and dry-run, not run for real (it changes the machine's clock).
- **Network faults:** `wifi` is written, dry-run and covered by a schedule test, not run on a real network. The rehearsal used process pauses and kills, not a dead network.
- **`govulncheck`, a history-wide secret scan, a long fuzz run.**
- **Giving anyone the pilot.** The kit is ready to be used after the soak passes, not before.

## Your part

1. Apply the SQLite upgrade (`go get github.com/mattn/go-sqlite3@v1.14.49 && go mod tidy`), run `go test ./...`, and keep `go.mod`/`go.sum` in your repo. Do this before the soak starts, so the soak tests what ships.
2. Merge nothing new into `main.go` today (no new top-level command). `sync verdict` is under `sync` and ships in `synccmd.go`.
3. Check the overwritten files: `.github/workflows/release.yml`, `.github/workflows/ci.yml`, `scripts/real-device/soak.sh`, `docs/site/site.json`.
4. Do the ten-minute rehearsal on your two real devices ([procedure](pilot/soak-runbook.md), step 0). Fix anything that breaks there.
5. Start the 72-hour soak and the chaos script on both devices, pull the power at least three times on each, and run the verdict at the end.
6. Read the latest `govulncheck` run, and run each fuzz target for an hour.
7. Do not give the beta to a pilot user until the verdict passes with zero open data-loss bugs.
