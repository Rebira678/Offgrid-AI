#!/usr/bin/env bash
# Day 57: does the .deb install, run and remove cleanly? Needs root and a Debian-family machine, and CHANGES the
# machine (installs then removes the package), so run it in a container or a throwaway VM.
#
#   sudo scripts/deb-smoke.sh path/to/offgrid_1.2.3_amd64.deb 1.2.3
set -euo pipefail
[ $# -eq 2 ] || { echo "usage: deb-smoke.sh FILE.deb VERSION" >&2; exit 2; }
DEB="$1"
WANT="$2"
[ "$(id -u)" = 0 ] || { echo "run as root (it installs a package)"; exit 1; }
[ -f "$DEB" ] || { echo "package file not found: $DEB" >&2; exit 2; }
echo "== metadata"; dpkg-deb -I "$DEB" | grep -E "Package|Version|Architecture|Depends"
echo "== contents"; LIST="$(dpkg-deb -c "$DEB")"; echo "$LIST"
grep -q ' \./usr/bin/offgrid$' <<<"$LIST" || { echo "no /usr/bin/offgrid in the package"; exit 1; }
if grep -E ' \./(etc|lib/systemd|usr/lib/systemd)/' <<<"$LIST"; then echo "the package must not install services or config"; exit 1; fi
echo "== install"; dpkg -i "$DEB"
trap 'rm -rf "${D:-}"; dpkg -r offgrid >/dev/null 2>&1 || true' EXIT
GOT="$(offgrid version)"; [ "$GOT" = "offgrid $WANT" ] || { echo "version is '$GOT', wanted 'offgrid $WANT'"; exit 1; }
D="$(mktemp -d)"
echo "== it works: a database, a task, a backup"
offgrid exec -db "$D/o.db" '{"intent":"create_task","title":"deb smoke","site":"1"}' | grep -q "Created T1"
offgrid backup create -db "$D/o.db" -out "$D/bak" >/dev/null
offgrid backup verify "$D/bak" >/dev/null
# health exits 0 (ok) or 1 (an alert fired, e.g. a nearly full disk on this machine); anything else is a failure
rc=0; offgrid health -db "$D/o.db" >/dev/null || rc=$?; [ "$rc" -le 1 ] || { echo "offgrid health failed with $rc"; exit 1; }
echo "== remove"; dpkg -r offgrid
[ ! -e /usr/bin/offgrid ] || { echo "/usr/bin/offgrid is still there after removal"; exit 1; }
echo "deb ok"
