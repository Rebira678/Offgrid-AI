#!/usr/bin/env bash
# Day 57: check a downloaded release before you run it.
#
#   scripts/verify-release.sh DIR [vX.Y.Z]
#
# DIR holds the files from a GitHub release (at least SHA256SUMS, SHA256SUMS.sigstore.json and the file you want).
# It checks, in order: (1) every file you downloaded matches SHA256SUMS; (2) SHA256SUMS was signed by this
# repository's release workflow, using cosign; (3) if the gh tool is there, the GitHub build-provenance attestation.
# Any failure stops it with a non-zero exit. Needs: sha256sum, cosign (https://docs.sigstore.dev/).
set -euo pipefail
[ $# -ge 1 ] && [ $# -le 2 ] || { echo "usage: verify-release.sh DIR [vX.Y.Z]" >&2; exit 2; }
DIR="$1"
TAG="${2:-}"
REPO="${OFFGRID_REPO:-Rebira678/Offgrid-AI}"
[ -d "$DIR" ] || { echo "not a directory: $DIR" >&2; exit 2; }
cd "$DIR"
[ -f SHA256SUMS ] && [ -f SHA256SUMS.sigstore.json ] || { echo "need SHA256SUMS and SHA256SUMS.sigstore.json in $DIR"; exit 1; }
echo "== 1. checksums of the files you have"
rc=0
CHK="$(LC_ALL=C sha256sum -c --ignore-missing SHA256SUMS)" || rc=$?
[ -z "$CHK" ] || printf '%s\n' "$CHK"
[ "$rc" -eq 0 ] || exit "$rc"
VERIFIED=()
while IFS= read -r line; do
  case "$line" in
    *": OK") VERIFIED+=("${line%: OK}") ;;
  esac
done <<<"$CHK"
[ "${#VERIFIED[@]}" -gt 0 ] || { echo "none of the files you downloaded is listed in SHA256SUMS"; exit 1; }
echo "== 2. signature on SHA256SUMS (cosign, keyless)"
command -v cosign >/dev/null 2>&1 || { echo "verify-release.sh: cosign is required (https://docs.sigstore.dev/)" >&2; exit 1; }
re_escape() { printf '%s' "$1" | sed 's/[][\.^$*+?(){}|]/\\&/g'; }
REPO_RE="$(re_escape "$REPO")"
if [ -n "$TAG" ]; then
  TAG_RE="$(re_escape "$TAG")"
else
  TAG_RE="v.*"
fi
ID_RE="^https://github.com/${REPO_RE}/\.github/workflows/release\.yml@refs/tags/${TAG_RE}\$"
cosign verify-blob SHA256SUMS --bundle SHA256SUMS.sigstore.json \
  --certificate-identity-regexp "$ID_RE" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
if command -v gh >/dev/null 2>&1; then
  echo "== 3. build provenance (GitHub attestation)"
  for f in "${VERIFIED[@]}"; do
    gh attestation verify "$f" --repo "$REPO"
  done
else
  echo "== 3. skipped: the gh tool is not installed (provenance is optional to check)"
fi
echo "verified"
