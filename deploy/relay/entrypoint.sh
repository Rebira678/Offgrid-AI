#!/bin/sh
# Makes the hub's device key on first start, says which device this is, then runs the command.
set -eu
key="${OFFGRID_IDENTITY_KEY:-/data/device.key}"
if [ ! -f "$key" ]; then
  offgrid identity init -key "$key"
fi
echo "offgrid relay: device key $key"
offgrid identity show -key "$key" || true
exec "$@"
