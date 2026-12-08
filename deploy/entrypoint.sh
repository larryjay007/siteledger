#!/bin/sh
# Starts the server. A volume mounted at /data is usually owned by root, which the unprivileged
# "siteledger" user cannot write to, so this script fixes the folder first and then drops
# privileges before running the server.
set -eu

STORAGE_DIR="${STORAGE_DIR:-/data/storage}"

if [ "$(id -u)" = "0" ]; then
  mkdir -p "$STORAGE_DIR"
  chown -R siteledger:siteledger "$STORAGE_DIR"
  exec setpriv --reuid=siteledger --regid=siteledger --clear-groups /app/server
fi

# Already unprivileged (for example a platform that forces a user): just run.
mkdir -p "$STORAGE_DIR"
exec /app/server
