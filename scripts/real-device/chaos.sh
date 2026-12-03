#!/usr/bin/env bash
# Day 58: break things on purpose while soak.sh runs, and write down exactly what was done and when.
#
#   [TARGET='offgrid sync run'] scripts/real-device/chaos.sh DURATION
#
#   DURATION   how long to keep breaking things, e.g. 72h (a Go-style duration: 90m, 72h, 30s)
#   TARGET     which process the "pause" and "restart" faults hit: a pattern matched against whole command lines
#              (pgrep -f), default "offgrid sync". Give it in the environment, not as an argument: an argument would
#              be part of this script's own command line, and the script would pause or kill itself.
#
# Run it on the machine whose network or process you want to disturb, beside soak.sh. Every fault is logged to
# chaos-STAMP.log with its time, so a divergence can be matched with what caused it.
#
#   ACTIONS=wifi,pause,restart,clock    which faults to use (default: pause,restart; wifi and clock are off unless asked)
#   MIN_GAP=300 MAX_GAP=1800            seconds between faults, chosen at random (defaults: 5 to 30 minutes)
#   WIFI_DOWN='nmcli radio wifi off'    commands to cut and restore the network (these are the defaults)
#   WIFI_UP='nmcli radio wifi on'       use an ssh or router command, or "sudo ip link set wlan0 down", if you prefer
#   PAUSE_MIN=30 PAUSE_MAX=120          how long a paused process stays stopped, seconds (these are the defaults)
#   CLOCK_MAX=600                       the most seconds the clock is moved, forward or back (needs root)
#   SEED=1                              makes the choice of faults repeatable
#   DRYRUN=1                            only print what it would do (rehearse the schedule without breaking anything)
#
# What each fault is:
#   pause    SIGSTOP the process for 30-120 s, then SIGCONT: a peer that is alive but not answering
#   restart  SIGKILL the process: a crash with no chance to clean up. soak.sh (SUPERVISE=1) starts it again
#   wifi     the network is off for 20-180 s, then on
#   clock    the system clock jumps forward or back by up to CLOCK_MAX seconds for 60 s, then is put back, and
#            NTP is asked to take over. THIS CHANGES THE MACHINE'S CLOCK: only on a machine you can fix.
# A power pull cannot be scripted: do those by hand with powerpull-writer.sh / powerpull-check.sh, and note the time.
set -euo pipefail
DUR="${1:?usage: [TARGET=pattern] chaos.sh DURATION}"
PATTERN="${TARGET:-offgrid sync}"
[ $# -le 1 ] || { echo "chaos.sh: give the target in TARGET=..., not as an argument" >&2; exit 2; }
ACTIONS="${ACTIONS:-pause,restart}"
MIN_GAP="${MIN_GAP:-300}"
MAX_GAP="${MAX_GAP:-1800}"
CLOCK_MAX="${CLOCK_MAX:-600}"
PAUSE_MIN="${PAUSE_MIN:-30}"
PAUSE_MAX="${PAUSE_MAX:-120}"
WIFI_DOWN="${WIFI_DOWN:-nmcli radio wifi off}"
WIFI_UP="${WIFI_UP:-nmcli radio wifi on}"
DRYRUN="${DRYRUN:-0}"
[ -n "${SEED:-}" ] && RANDOM="$SEED"

to_seconds() {
  local d="$1" total=0 n u
  while [[ "$d" =~ ^([0-9]+)([hms])(.*)$ ]]; do
    n="${BASH_REMATCH[1]}"; u="${BASH_REMATCH[2]}"; d="${BASH_REMATCH[3]}"
    case "$u" in h) total=$((total + n * 3600)) ;; m) total=$((total + n * 60)) ;; s) total=$((total + n)) ;; esac
  done
  [ -z "$d" ] && [ "$total" -gt 0 ] || { echo "chaos.sh: cannot read the duration" >&2; exit 2; }
  echo "$total"
}
secs="$(to_seconds "$DUR")"
[ "$MIN_GAP" -gt 0 ] && [ "$MIN_GAP" -le "$MAX_GAP" ] || { echo "chaos.sh: invalid MIN_GAP/MAX_GAP" >&2; exit 2; }
[ "$PAUSE_MIN" -gt 0 ] && [ "$PAUSE_MIN" -le "$PAUSE_MAX" ] || { echo "chaos.sh: invalid PAUSE_MIN/PAUSE_MAX" >&2; exit 2; }
IFS=, read -r -a acts <<<"$ACTIONS"
for a in "${acts[@]}"; do
  case "$a" in wifi|pause|restart|clock) ;; *) echo "chaos.sh: unknown action '$a' (wifi, pause, restart, clock)" >&2; exit 2 ;; esac
done
log="chaos-$(date +%Y%m%d-%H%M%S).log"
say() { echo "$(date -u +%FT%TZ) $*" | tee -a "$log"; }
rand() { echo $((${1} + RANDOM % (${2} - ${1} + 1))); }   # rand LOW HIGH
run() { if [ "$DRYRUN" = 1 ]; then say "[dry run] $*"; else bash -c "$*" >>"$log" 2>&1 || say "command failed: $*"; fi; }
nap() { if [ "$DRYRUN" = 1 ]; then :; else sleep "$1"; fi; }

# sig SIGNAL: send SIGNAL to every process whose command line matches the target, except this script and its ancestors.
sig() {
  local pids p n=0 skip="" cur="$$"
  while [ -n "$cur" ] && [ "$cur" -gt 1 ]; do
    skip="$skip -e $cur"
    cur="$(ps -o ppid= -p "$cur" 2>/dev/null | tr -d ' ' || true)"
  done
  pids="$(pgrep -f -- "$PATTERN" 2>/dev/null | grep -vx $skip || true)"
  for p in $pids; do kill "-$1" "$p" 2>/dev/null && n=$((n + 1)); done
  [ "$n" -gt 0 ]
}

# Whatever happens, a stopped process is continued, the network is back, and the clock is put right.
paused=0; wifi_off=0; skew=0
restore() {
  [ "$paused" = 1 ] && { sig CONT || true; paused=0; say "restored: continued $PATTERN"; }
  [ "$wifi_off" = 1 ] && { run "$WIFI_UP"; wifi_off=0; say "restored: network on"; }
  if [ "$skew" != 0 ]; then date -s "@$(( $(date +%s) - skew ))" >/dev/null 2>&1 || true; timedatectl set-ntp true >/dev/null 2>&1 || true; skew=0; say "restored: clock put back"; fi
}
trap restore EXIT INT TERM

say "chaos: $DUR, actions=$ACTIONS, gap ${MIN_GAP}-${MAX_GAP}s, target='$PATTERN', dry-run=$DRYRUN, seed=${SEED:-none}"
end=$((SECONDS + secs)); n=0
while [ "$SECONDS" -lt "$end" ]; do
  gap="$(rand "$MIN_GAP" "$MAX_GAP")"
  [ $((SECONDS + gap)) -lt "$end" ] || break
  say "next fault in ${gap}s"
  if [ "$DRYRUN" = 1 ]; then SECONDS=$((SECONDS + gap)); else sleep "$gap"; fi
  a="${acts[$((RANDOM % ${#acts[@]}))]}"; n=$((n + 1))
  case "$a" in
    pause)
      d="$(rand "$PAUSE_MIN" "$PAUSE_MAX")"; say "fault $n: pause $PATTERN for ${d}s"
      if [ "$DRYRUN" != 1 ]; then sig STOP && paused=1 || say "nothing matched '$PATTERN'"; fi
      nap "$d"; if [ "$DRYRUN" != 1 ]; then restore; fi ;;
    restart)
      say "fault $n: kill -9 $PATTERN"
      if [ "$DRYRUN" != 1 ]; then sig KILL || say "nothing matched '$PATTERN'"; fi ;;
    wifi)
      d="$(rand 20 180)"; say "fault $n: network off for ${d}s"
      run "$WIFI_DOWN"; wifi_off=1; nap "$d"; if [ "$DRYRUN" != 1 ]; then restore; fi ;;
    clock)
      delta="$(rand 1 "$CLOCK_MAX")"; [ $((RANDOM % 2)) = 0 ] && delta=$((-delta))
      say "fault $n: clock moves ${delta}s for 60s"
      if [ "$DRYRUN" != 1 ]; then
        if [ "$(id -u)" != 0 ]; then say "clock fault needs root: skipped"; else date -s "@$(( $(date +%s) + delta ))" >/dev/null && skew=$delta; fi
      fi
      nap 60; if [ "$DRYRUN" != 1 ]; then restore; fi ;;
  esac
done
say "chaos finished: $n faults"
