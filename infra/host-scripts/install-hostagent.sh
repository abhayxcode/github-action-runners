#!/usr/bin/env bash
# install-hostagent.sh — install the blaze hostagent binary + systemd unit.
#
# Expects (rsync'd in beforehand):
#   /home/ubuntu/blaze-build/bin/hostagent              linux/amd64 (or arm64) binary
#   /home/ubuntu/blaze-build/blaze-hostagent.service    systemd unit file
#
# Expects a token file at /etc/blaze/hostagent.env created by the operator:
#   BLAZE_HOSTAGENT_TOKEN=<some long random secret>
#
# Run as: sudo bash install-hostagent.sh

set -euo pipefail

SRC_BIN=/home/ubuntu/blaze-build/bin/hostagent
SRC_UNIT=/home/ubuntu/blaze-build/blaze-hostagent.service
ENV_FILE=/etc/blaze/hostagent.env

[ -f "$SRC_BIN" ]  || { echo "missing: $SRC_BIN"  >&2; exit 1; }
[ -f "$SRC_UNIT" ] || { echo "missing: $SRC_UNIT" >&2; exit 1; }

install -d -m 0755 /opt/blaze/bin
install -d -m 0750 /etc/blaze
install -d -m 0755 /var/lib/blaze

install -m 0755 "$SRC_BIN" /opt/blaze/bin/hostagent
install -m 0644 "$SRC_UNIT" /etc/systemd/system/blaze-hostagent.service

if [ ! -f "$ENV_FILE" ]; then
    TOKEN=$(head -c 32 /dev/urandom | base64 | tr -d '\n=+/')
    umask 077
    cat > "$ENV_FILE" <<EOF
BLAZE_HOSTAGENT_TOKEN=$TOKEN
EOF
    chmod 0600 "$ENV_FILE"
    echo "generated $ENV_FILE — copy this token into controlplane env (BLAZE_HOST_AGENT_TOKEN):"
    echo "  $TOKEN"
fi

systemctl daemon-reload
systemctl enable --now blaze-hostagent
systemctl status blaze-hostagent --no-pager || true
