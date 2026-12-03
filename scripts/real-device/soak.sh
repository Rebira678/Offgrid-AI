#!/usr/bin/env bash
# Checkpoint 1 soak: two real devices, signed ops, memory and goroutines watched.
#
#   On the node (the Pi, or the second machine):
#       ./soak.sh node   node.db key [DURATION]
#   On the laptop:
#       ./soak.sh laptop laptop.db key http://NODE:7878 [DURATION]
#
#   DURATION is a Go duration, default 1h. Start the node first, then the laptop,
#   and give them the same DURATION. Each side makes its own device key if it has
#   none ("offgrid identity init"), writes a task or a note every few seconds,
#   syncs, samples its own memory and goroutines every 10 s into a file, and at
#   the end checks that every op is signed and judges the samples.
#
#   OFFGRID=./offgrid-arm64   which binary to run (default: offgrid on PATH)
#   MIN_DURATION=10m          shortest run that gets a verdict (rehearse with MIN_DURATION=10s)
#   WRITE_EVERY=3             seconds between writes
#   PROFILE=light             node profile for the process under test: light, full or auto (Day 51)
#   MAX_RSS_MIB=128           memory budget: the soak fails if RSS ever peaked above it (default: none)
#   PPROF=127.0.0.1:6060      serve pprof on this machine while it runs, and (Day 58) save a goroutine and a heap
#                             snapshot into soak-ROLE-STAMP.pprof/ every PPROF_EVERY seconds (default 3600)
#   SUPERVISE=1               restart the server / sync loop if it dies (kill -9, crash), as systemd Restart=always
#                             would; the chaos script kills them on purpose. 0 turns it off.
#
# Day 58: the soak also writes soak-ROLE-STAMP.ledger, one line per write the device ACKNOWLEDGED. After both sides
# are stopped and a last sync is done, `offgrid sync verdict` checks the ledgers against both databases. See
# docs/pilot/soak-runbook.md for the 72-hour procedure and scripts/real-device/chaos.sh for the faults.
#
# The key file is the SAME shared key on both machines (openssl rand -hex 32).
# Sync is signed, not encrypted: use a network you trust.
set -euo pipefail

OFFGRID="${OFFGRID:-offgrid}"
MIN_DURATION="${MIN_DURATION:-10m}"
WRITE_EVERY="${WRITE_EVERY:-3}"
PROFILE="${PROFILE:-full}"
MAX_RSS_MIB="${MAX_RSS_MIB:-0}"
SUPERVISE="${SUPERVISE:-1}"
PPROF_EVERY="${PPROF_EVERY:-3600}"
nodeflags=(-profile "$PROFILE")
[ -n "${PPROF:-}" ] && nodeflags+=(-pprof "$PPROF")

role="${1:-}"
case "$role" in
node)   db="${2:?usage: soak.sh node DB KEYFILE [DURATION]}";           key="${3:?need KEYFILE}"; dur="${4:-1h}" ;;
laptop) db="${2:?usage: soak.sh laptop DB KEYFILE PEER_URL [DURATION]}"; key="${3:?need KEYFILE}"; peer="${4:?need PEER_URL}"; dur="${5:-1h}" ;;
*) sed -n '2,20p' "$0"; exit 2 ;;
esac

# Go durations ("1h", "90m", "30s") to seconds, for the writer loop.
to_seconds() {
  local d="$1" total=0 n u
  while [[ "$d" =~ ^([0-9]+)([hms])(.*)$ ]]; do
    n="${BASH_REMATCH[1]}"; u="${BASH_REMATCH[2]}"; d="${BASH_REMATCH[3]}"
    case "$u" in h) total=$((total + n * 3600)) ;; m) total=$((total + n * 60)) ;; s) total=$((total + n)) ;; esac
  done
  [ -z "$d" ] && [ "$total" -gt 0 ] || { echo "soak.sh: cannot read the duration" >&2; exit 2; }
  echo "$total"
}
secs="$(to_seconds "$dur")"

stamp="$(date +%Y%m%d-%H%M%S)"
stats="soak-$role-$stamp.stats"
log="soak-$role-$stamp.log"
ledger="soak-$role-$stamp.ledger"
: >"$ledger"
echo "== Checkpoint 1 soak: $role, $dur. Samples: $stats. Log: $log"
"$OFFGRID" version | head -1 | tee -a "$log"
uname -srm | tee -a "$log"
grep -m1 'model name\|Model' /proc/cpuinfo 2>/dev/null | tee -a "$log" || true
free -m 2>/dev/null | head -2 | tee -a "$log" || true

# Every device needs a key of its own, or its ops are unsigned.
if ! "$OFFGRID" identity show >/dev/null 2>&1; then
  "$OFFGRID" identity init | tee -a "$log"
fi
"$OFFGRID" identity show | tee -a "$log"

writer() {  # every WRITE_EVERY seconds: a task, and a note on the previous one
  local end=$((SECONDS + secs)) i=0
  while [ "$SECONDS" -lt "$end" ]; do
    i=$((i + 1))
    # Only a write the program acknowledged (exit 0) goes in the ledger: those are the ones that must never be lost.
    if "$OFFGRID" exec -db "$db" "{\"intent\":\"create_task\",\"title\":\"$role soak $i\",\"priority\":\"medium\"}" >/dev/null; then
      echo "$role soak $i" >>"$ledger"
    else
      echo "write $i failed" >>"$log"
    fi
    sleep "$WRITE_EVERY"
  done
}

# supervise NAME CMD...: run CMD; if it exits before the soak is over, say so and start it again.
supervise() {
  local name="$1"; shift
  local end=$((SECONDS + secs + 30)) rc
  while [ "$SECONDS" -lt "$end" ]; do
    # timeout stops the process at the end of the soak with SIGINT (a clean stop); a crash or kill -9 before then
    # ends the process early and the loop starts it again.
    rc=0; timeout -s INT "$((end - SECONDS))s" "$@" >>"$log" 2>&1 || rc=$?
    [ "$SUPERVISE" = 1 ] || break
    { [ "$rc" = 0 ] || [ "$rc" = 124 ] || [ "$rc" = 130 ]; } && break
    echo "$(date -u +%FT%TZ) $name exited with $rc; restarting in 2s" | tee -a "$log"
    sleep 2
  done
}

# Hourly profiles from the process's pprof port, if one was asked for.
pprofdir="soak-$role-$stamp.pprof"
snapshots() {
  [ -n "${PPROF:-}" ] || return 0
  mkdir -p "$pprofdir"
  local n=0
  while true; do
    printf -v nn '%03d' "$n"
    curl -fsS --max-time 20 "http://$PPROF/debug/pprof/goroutine?debug=1" -o "$pprofdir/goroutine-$nn.txt" 2>>"$log" || echo "pprof snapshot $nn failed (server restarting?)" >>"$log"
    curl -fsS --max-time 30 "http://$PPROF/debug/pprof/heap" -o "$pprofdir/heap-$nn.pb.gz" 2>>"$log" || true
    n=$((n + 1))
    sleep "$PPROF_EVERY"
  done
}
pids=()
cleanup() { for p in "${pids[@]:-}"; do kill "$p" 2>/dev/null || true; done; }
trap cleanup EXIT

if [ "$role" = node ]; then
  # The node serves; its own writer runs beside it. -create: the database is new.
  "$OFFGRID" exec -db "$db" '{"intent":"create_task","title":"node soak start"}' >/dev/null
  supervise serve "$OFFGRID" sync serve -db "$db" -addr "${LISTEN:-0.0.0.0:7878}" -key-file "$key" -stats "$stats" -stats-every 10s "${nodeflags[@]}" &
  pids+=($!)
  snapshots & pids+=($!)
  sleep 2
  writer
  # Leave the server up a little longer so the laptop can finish its last round.
  sleep 20
  for p in "${pids[@]}"; do pkill -INT -P "$p" 2>/dev/null || true; kill "$p" 2>/dev/null || true; done
  wait 2>/dev/null || true
  pids=()
else
  "$OFFGRID" exec -db "$db" '{"intent":"create_task","title":"laptop soak start"}' >/dev/null
  supervise run "$OFFGRID" sync run -db "$db" -peer "$peer" -key-file "$key" -every 2s -stats "$stats" -stats-every 10s "${nodeflags[@]}" &
  runpid=$!
  pids+=($runpid)
  snapshots & pids+=($!)
  writer
  wait "$runpid" || echo "sync run exited non-zero (see $log)" | tee -a "$log"
  # One quiet round so nothing written in the last moment is left behind.
  "$OFFGRID" sync once -db "$db" -peer "$peer" -key-file "$key" 2>&1 | tee -a "$log"
fi

echo | tee -a "$log"
echo "== Results ($role)" | tee -a "$log"
"$OFFGRID" sync summary -db "$db" 2>&1 | tee -a "$log"
echo "(compare the state hash line with the other machine's: they must be identical once both are quiet)" | tee -a "$log"
"$OFFGRID" store -db "$db" verify 2>&1 | tee -a "$log"
rc=0
"$OFFGRID" sync stats -min-duration "$MIN_DURATION" -max-rss "$MAX_RSS_MIB" "$stats" 2>&1 | tee -a "$log" || rc=$?
echo "Ledger: $ledger ($(grep -c . "$ledger") acknowledged writes). Snapshots: $(ls "$pprofdir" 2>/dev/null | wc -l) files in $pprofdir."
echo "Next, with both sides stopped and one last 'sync once' done:"
echo "  offgrid sync verdict -db NODE.db -db LAPTOP.db -ledger node.ledger -ledger laptop.ledger -stats node.stats -stats laptop.stats"
echo "Keep $stats, $ledger, $log and $pprofdir."
exit "$rc"
