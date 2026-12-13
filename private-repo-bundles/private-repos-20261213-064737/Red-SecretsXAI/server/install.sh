#!/bin/bash
# Install rsx-keyd on your server. Run as root.
set -euo pipefail
PREFIX=/opt/rsx-keyd
USER=rsx-keyd
HERE=$(cd "$(dirname "$0")" && pwd)

id -u "$USER" >/dev/null 2>&1 || useradd --system --home "$PREFIX" --shell /usr/sbin/nologin "$USER"
install -d -m 0755 -o root -g root "$PREFIX" "$PREFIX/bin"
install -d -m 0700 -o "$USER" -g "$USER" "$PREFIX/keys" "$PREFIX/state"
install -m 0755 -o root -g root "$HERE/rsx_keyd.py" "$PREFIX/bin/rsx_keyd.py"
install -m 0755 -o root -g root "$HERE/rotate.sh" "$PREFIX/bin/rotate.sh"
# rotate (cron as root) must write keys owned by $USER
chown -R "$USER:$USER" "$PREFIX/keys" "$PREFIX/state"
# Audit log: dir + file owned by the service user so `serve` (runs as $USER) can append.
LOGDIR=/var/log/rsx-keyd
LOGFILE=$LOGDIR/audit.log
install -d -m 0750 -o "$USER" -g "$USER" "$LOGDIR"
[ -e "$LOGFILE" ] || install -m 0660 -o "$USER" -g "$USER" /dev/null "$LOGFILE"
chown "$USER:$USER" "$LOGFILE"; chmod 0660 "$LOGFILE"

# Seed first key if none
if [ -z "$(RSX_KEYDIR=$PREFIX/keys "$PREFIX/bin/rsx_keyd.py" list)" ] || [ "$(RSX_KEYDIR=$PREFIX/keys "$PREFIX/bin/rsx_keyd.py" list)" = "(empty)" ]; then
  RSX_KEYDIR=$PREFIX/keys "$PREFIX/bin/rsx_keyd.py" rotate
fi

# Cron: rotate every 8 hours
CRON="0 */8 * * * root RSX_KEYDIR=$PREFIX/keys RSX_LOGFILE=$LOGFILE $PREFIX/bin/rotate.sh"
grep -q rsx-keyd /etc/crontab 2>/dev/null || echo "$CRON" >> /etc/crontab

# Forced-command SSH key: operator must append a line like:
#   command="/opt/rsx-keyd/bin/rsx_keyd.py serve",no-port-forwarding,no-X11-forwarding,no-agent-forwarding,no-pty <pubkey>
AUTH=/etc/ssh/rsx_keyd_authorized_keys
touch "$AUTH"; chown root:"$USER" "$AUTH"; chmod 0640 "$AUTH"
# Prefer a Match block; write a snippet the admin can include.
cat > /etc/ssh/sshd_config.d/50-rsx-keyd.conf <<SC
# Red-SecretsXAI key fetch (forced command only; keys-only)
Match User $USER
    AuthorizedKeysFile $AUTH
    PasswordAuthentication no
    PubkeyAuthentication yes
    AllowTcpForwarding no
    X11Forwarding no
    PermitTTY no
    ForceCommand $PREFIX/bin/rsx_keyd.py serve
SC
echo "Installed. Add the client public key to $AUTH (ForceCommand already set in Match)."
echo "Then: systemctl reload sshd"
echo "Test: ssh -i <client_key> $USER@<host> get"
echo "Env overrides: RSX_KEYDIR RSX_STATEDIR RSX_LOGFILE RSX_RATE_MAX RSX_RATE_WINDOW"

echo "CLIENT: set RSX_SSH_HOST and pin the host key:"
echo "  ssh-keyscan -H <host> >> ~/.ssh/known_hosts.rsx && chmod 600 ~/.ssh/known_hosts.rsx"
echo "  export RSX_SSH_KNOWN_HOSTS=~/.ssh/known_hosts.rsx"
echo "GetMap uses StrictHostKeyChecking=yes when RSX_SSH_KNOWN_HOSTS is set."
