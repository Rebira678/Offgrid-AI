#!/bin/sh
# Makes the hub's device key on first start, says which device this is, then runs the command.
set -eu
key="${OFFGRID_IDENTITY_KEY:-/data/device.key}"
mkdir -p "$(dirname "$key")"
if [ ! -f "$key" ]; then
  offgrid identity init -key "$key"
  chmod 600 "$key" 2>/dev/null || true
fi
echo "offgrid relay: device key $key"
offgrid identity show -key "$key" || true
exec "$@"
