#!/usr/bin/env bash
# Day 57: is the build reproducible? Builds the program twice from copies of the tree at different paths, with the
# release flags, and compares the bytes. With --against ARCHIVE it also compares with the offgrid inside a published
# tar.gz.
#
#   scripts/repro-check.sh [--version 1.2.3] [--against offgrid-v1.2.3-linux-amd64.tar.gz]
#
# Exit 0 only if every build is byte-identical. Measured and claimed: same machine type, same Go version, same C
# compiler, same path-independent flags (-trimpath). A different compiler or Go version WILL change the bytes.
set -euo pipefail
ORIG_PWD="$PWD"
cd "$(dirname "$0")/.."
VER=0.0.0-repro
AGAINST=""
while [ $# -gt 0 ]; do
  case "$1" in
    --version) [ $# -ge 2 ] || { echo "--version requires a value" >&2; exit 2; }; VER="$2"; shift 2 ;;
    --against) [ $# -ge 2 ] || { echo "--against requires a value" >&2; exit 2; }; AGAINST="$2"; shift 2 ;;
    *) echo "unknown option $1" >&2; exit 2 ;;
  esac
done
[ -n "$VER" ] || { echo "--version must not be empty" >&2; exit 2; }
case "$VER" in *[[:space:]\'\"]*) echo "--version contains invalid characters" >&2; exit 2 ;; esac
if [ -n "$AGAINST" ]; then
  case "$AGAINST" in
    /*) ;;
    *) AGAINST="$ORIG_PWD/$AGAINST" ;;
  esac
  [ -f "$AGAINST" ] || { echo "archive not found: $AGAINST" >&2; exit 2; }
fi
T="$(mktemp -d)"; trap 'rm -rf "$T"' EXIT
build() { # build N subdir: copy the tree to a different path and build there
  local sub="$T/$1/$2"
  mkdir -p "$sub"
  tar --exclude=.git --exclude=bin --exclude=dist --exclude=site --exclude='*.zip' --exclude='*.deb' --exclude=./offgrid --exclude=cmd/offgrid/offgrid -cf - . | tar -xf - -C "$sub"
  (cd "$sub" && CGO_ENABLED=1 go build -trimpath -buildvcs=false -ldflags "-s -w -X main.version=$VER" -o "$T/$1/offgrid" ./cmd/offgrid)
}
# Use distinct path lengths so -trimpath / CGO prefix mapping is genuinely exercised.
build one a
build two deeper/nested/workspace/path
A="$(sha256sum "$T/one/offgrid" | cut -d' ' -f1)"; B="$(sha256sum "$T/two/offgrid" | cut -d' ' -f1)"
echo "build 1: $A"; echo "build 2: $B"
[ "$A" = "$B" ] || { echo "NOT reproducible: two builds of the same tree differ"; exit 1; }
if [ -n "$AGAINST" ]; then
  mkdir -p "$T/pub" && tar -xzf "$AGAINST" -C "$T/pub"
  shopt -s nullglob
  bins=("$T"/pub/*/offgrid)
  shopt -u nullglob
  if [ "${#bins[@]}" -eq 0 ] && [ -f "$T/pub/offgrid" ]; then
    bins=("$T/pub/offgrid")
  fi
  [ "${#bins[@]}" -eq 1 ] && [ -f "${bins[0]}" ] || { echo "archive does not contain a unique offgrid binary: $AGAINST" >&2; exit 1; }
  P="$(sha256sum "${bins[0]}" | cut -d' ' -f1)"
  echo "published: $P"
  [ "$A" = "$P" ] || { echo "NOT reproducible: the published binary differs from a fresh build of this tree"; exit 1; }
fi
echo "reproducible: byte-identical"
