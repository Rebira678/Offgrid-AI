#!/usr/bin/env bash
# Day 60: the go/no-go check before tagging a beta. It refuses to pass while any promise is unproven.
#
#   scripts/beta-gate.sh vX.Y.Z-beta.N SOAK-VERDICT.txt
#
# SOAK-VERDICT.txt is the output of `offgrid sync verdict` from the real 72-hour soak. The gate does not run
# anything: it reads the repository and that file, prints one line per check, and exits 1 if any failed.
# ROOT overrides the repository (the tests use it).
set -uo pipefail
[ $# -eq 2 ] || { echo "usage: beta-gate.sh vX.Y.Z-beta.N SOAK-VERDICT.txt" >&2; exit 2; }
TAG="$1"
VERDICT="$2"
ROOT="${ROOT:-$(cd "$(dirname "$0")/.." && pwd)}"
cd "$ROOT" || exit 2
fail=0
ok()  { printf 'PASS  %s\n' "$1"; }
bad() { printf 'FAIL  %s\n' "$1"; fail=1; }

if [[ "$TAG" =~ ^v[0-9]+\.[0-9]+\.[0-9]+-beta\.[0-9]+$ ]]; then ok "tag $TAG has the form vX.Y.Z-beta.N"; else bad "tag $TAG is not of the form vX.Y.Z-beta.N"; fi

ver=""
if [ -f go.mod ]; then
  ver=$(sed -nE 's#^[[:space:]]*(require[[:space:]]+)?github.com/mattn/go-sqlite3 v([0-9]+\.[0-9]+\.[0-9]+).*#\2#p' go.mod | head -1)
fi
if [ -n "$ver" ] && [ "$(printf '%s\n%s\n' 1.14.49 "$ver" | sort -V | head -1)" = "1.14.49" ]; then ok "go-sqlite3 v$ver (SQLite 3.53.4 or newer)"; else bad "go-sqlite3 is v${ver:-missing}; apply v1.14.49 or newer (docs/security-review-day58.md)"; fi

if [ -f "$VERDICT" ] && grep -q '^PASS ' "$VERDICT" && grep -q '^SOAK PASSED' "$VERDICT" && ! grep -q '^FAIL' "$VERDICT"; then ok "soak verdict: passed, no failing check"; else bad "soak verdict $VERDICT is missing, failed, or has a failing check"; fi

if [ -f docs/pilot/soak-report.md ] && ! grep -q '___' docs/pilot/soak-report.md; then ok "soak report has no blanks"; else bad "docs/pilot/soak-report.md is missing or still has ___ blanks"; fi
if [ -f docs/pilot/soak-report.md ] && grep -Eq 'Count: *0([^0-9]|$)' docs/pilot/soak-report.md; then ok "soak report states zero open data-loss bugs"; else bad "soak report does not state 'Count: 0' open data-loss bugs"; fi

num=${TAG#v}
if [ -f CHANGELOG.md ] && awk -v p="## [$num]" 'index($0, p) == 1 { found=1; exit } END { exit !found }' CHANGELOG.md; then ok "CHANGELOG has an entry for $num"; else bad "CHANGELOG.md has no '## [$num]' entry"; fi

left=""
for f in docs/public-beta-writeup.md docs/next-30-days.md docs/known-issues.md docs/pilot/feedback.md CHANGELOG.md; do
  if [ -f "$f" ] && grep -Eq '\{\{[A-Z0-9_]+\}\}' "$f"; then
    left="$left$f "
  fi
done
if [ -z "$left" ]; then ok "no {{PLACEHOLDER}} left in the write-up, plan, known issues, feedback form or changelog"; else bad "placeholders left in: $left"; fi

if command -v git >/dev/null && git rev-parse --git-dir >/dev/null 2>&1; then
  if [ -z "$(git status --porcelain)" ]; then ok "working tree is clean"; else bad "working tree has uncommitted changes"; fi
  if git rev-parse -q --verify "refs/tags/$TAG" >/dev/null; then bad "tag $TAG already exists"; else ok "tag $TAG is not used yet"; fi
fi

if [ "$fail" = 0 ]; then echo; echo "GO: every check passed. This does not replace reading the release notes."; else echo; echo "NO-GO: fix the FAIL lines above."; fi
exit "$fail"
