#!/bin/sh
# Nightly online RedX snapshot (both databases: redxai_accounts and ra) + a copy of the server's key/env files,
# into /var/backups/redxai (root only). Keeps 14 days. The admin key is read from /etc/redx/backup.env (0600).
set -eu
umask 077
DIR=/var/backups/redxai
mkdir -p "$DIR"; chmod 700 "$DIR"
TS=$(date -u +%Y%m%dT%H%M%SZ)
. /etc/redx/backup.env   # sets REDX_KEY (admin scope); never printed
export REDX_KEY
/opt/redxai/bin/redx backup --addr http://127.0.0.1:7777 --out "$DIR/redx-$TS.tgz"
# Needed to restore: the data key (encrypts TOTP secrets/phones/signing keys) and ra-core sealing/store keys.
tar -czf "$DIR/config-$TS.tgz" -C / etc/redx etc/redxai-accounts etc/ra-core etc/caddy/Caddyfile
find "$DIR" -name 'redx-*.tgz' -mtime +14 -delete
find "$DIR" -name 'config-*.tgz' -mtime +14 -delete
echo "backup ok: $DIR/redx-$TS.tgz"
