# The 72-hour chaos soak: procedure

For the person running it. **A pilot user gets nothing that has not first run unattended for 72 hours on real devices, with faults injected on purpose.** This page is the procedure. The numbers it produces go in the [soak report](soak-report.md).

## What you need

Two real devices that will stay on for three days: the **node** (a Pi or a small machine) and the **laptop**, on the same network, the same release binary on both (verify it first: [releasing](../releasing.md)). A `curl`, `openssl` and `bash` on each. Root only if you choose the clock fault.

## 0. Rehearse for ten minutes

Never start a 72-hour run you have not rehearsed. On the node and the laptop, with the key file copied across:

```bash
openssl rand -hex 32 > soak.key       # once, on one machine; copy the file to the other
MIN_DURATION=10s PPROF=127.0.0.1:6060 PPROF_EVERY=20 scripts/real-device/soak.sh node node.db soak.key 10m
MIN_DURATION=10s PPROF=127.0.0.1:6060 PPROF_EVERY=20 scripts/real-device/soak.sh laptop laptop.db soak.key http://NODE:7878 10m
```

and beside each, `DRYRUN=1 TARGET='offgrid sync' scripts/real-device/chaos.sh 10m` to see the schedule. Then run the verdict (step 4) with `-allow-short`. If any step fails now, fix it now.

## 1. Start (72 hours)

On both devices, from the repository folder, in a terminal that survives logout (`tmux` or `screen`):

```bash
# node
PPROF=127.0.0.1:6060 MAX_RSS_MIB=128 scripts/real-device/soak.sh node node.db soak.key 72h
# laptop
PPROF=127.0.0.1:6060 MAX_RSS_MIB=128 scripts/real-device/soak.sh laptop laptop.db soak.key http://NODE:7878 72h
```

`MAX_RSS_MIB` is the memory budget: the soak fails if the process ever peaked above it. Set it to what the product spec promises for this device.

Each side writes a task every 3 seconds, syncs, samples its own memory and goroutines every 10 seconds, saves goroutine and heap snapshots every hour, and keeps a ledger of every write the program acknowledged. If the sync process dies, `SUPERVISE=1` restarts it, as a service manager would.

## 2. Break things (the same 72 hours)

On each device, in a second terminal. The target is given in the environment:

```bash
TARGET='offgrid sync serve' ACTIONS=pause,restart,wifi scripts/real-device/chaos.sh 72h     # node
TARGET='offgrid sync run'   ACTIONS=pause,restart,wifi scripts/real-device/chaos.sh 72h     # laptop
```

It kills and pauses the sync process at random and cuts the network for up to three minutes, every 5 to 30 minutes, and logs each fault with its time. Add `clock` to ACTIONS only on a machine where you can fix the date by hand (it needs root, and moves the clock up to 10 minutes for a minute, then puts it back). `wifi` needs `nmcli` (or set `WIFI_DOWN` and `WIFI_UP`).

**Power pulls are by hand.** At least three times in the 72 hours, on each device, pull the power with no warning (not shutdown). Write down the time. Use `powerpull-writer.sh` and `powerpull-check.sh` for the check that no acknowledged write was lost (see its header). After power returns, start soak.sh's server again with the same arguments and a short duration so the run is not extended: the verdict does not mind a gap.

## 3. Watch, lightly

- `offgrid health -db node.db` and `offgrid metrics slo -db node.db` once a day.
- Do not "fix" anything by hand during the run. If it breaks, note the time and let the run continue: a failure is the result.

## 4. Verdict

When both soak.sh runs have ended: stop everything, do one last round, then judge.

```bash
offgrid sync once -db laptop.db -peer http://NODE:7878 -key-file soak.key     # with the node serving
# stop the node's server, then:
offgrid sync verdict -db node.db -db laptop.db \
  -ledger soak-node-*.ledger -ledger soak-laptop-*.ledger \
  -stats soak-node-*.stats -stats soak-laptop-*.stats \
  -pprof-dir soak-node-*.pprof -pprof-dir soak-laptop-*.pprof
```

It prints PASS or FAIL per check and exits 0 only if every one passed:

| Check | Fails when |
|---|---|
| state hash identical | the two replicas hold different ops or a different task view |
| no lost writes | any task a device acknowledged is missing from either database |
| integrity | the hash chain, signatures, or the view versus a replay of the log are wrong |
| memory and goroutines | goroutines or memory grew beyond the limits after warm-up, or the run was too short to judge |
| pprof goroutines | the hourly goroutine counts climb |

A failure is not "bad luck". A state-hash difference or a lost write is a data-loss bug: keep both database files, both ledgers, both `.log` files and `chaos-*.log`, and stop. Nothing goes to a pilot user until it is understood and fixed and a new soak passes.

## 5. Write it down

Fill in [soak-report.md](soak-report.md) with the numbers, the faults (count by kind from `chaos-*.log`), the power pulls, and the verdict output pasted in full. Keep the hourly heap profiles: `go tool pprof -base heap-001.pb.gz heap-070.pb.gz` shows what grew.

## What this does not test

- Real users' habits, and weeks rather than days.
- A phone: the phone app is checked by `scripts/phone-e2e.js` and by hand, not by this soak.
- Disk wear, battery behaviour, or heat.
- A slow or lossy radio link. `wifi` is on or off.
- Clock faults, unless you added `clock`.
