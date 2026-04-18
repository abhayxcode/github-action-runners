#!/usr/bin/env bash
# setup-tap.sh — create a numbered tap device attached to blaze-br0.
#
# Usage:
#   setup-tap.sh <index>          # create (or reuse) tap<index>
#   setup-tap.sh <index> delete   # remove tap<index>
#
# Index is an integer 0..999. Tap name is "tap<index>".
#
# The tap is owned by the invoking user (via `ip tuntap`) so Firecracker
# running unprivileged can open /dev/net/tun for it. The tap is enslaved
# to blaze-br0 and brought up; IP configuration belongs to the guest.

set -euo pipefail

BRIDGE="${BRIDGE:-blaze-br0}"
IDX="${1:-}"
ACTION="${2:-create}"

if [ -z "$IDX" ] || ! [[ "$IDX" =~ ^[0-9]+$ ]]; then
    echo "usage: $0 <index> [create|delete]" >&2
    exit 2
fi
TAP="tap${IDX}"

case "$ACTION" in
create)
    if ! ip link show "$BRIDGE" >/dev/null 2>&1; then
        echo "bridge $BRIDGE not found — run setup-networking.sh first" >&2
        exit 1
    fi
    if ip link show "$TAP" >/dev/null 2>&1; then
        echo "[tap] $TAP already exists, ensuring config"
    else
        sudo ip tuntap add dev "$TAP" mode tap user "${SUDO_USER:-$USER}"
    fi
    sudo ip link set "$TAP" master "$BRIDGE"
    sudo ip link set "$TAP" up
    echo "$TAP attached to $BRIDGE"
    ;;
delete)
    if ip link show "$TAP" >/dev/null 2>&1; then
        sudo ip link set "$TAP" down || true
        sudo ip tuntap del dev "$TAP" mode tap
        echo "$TAP deleted"
    else
        echo "$TAP does not exist"
    fi
    ;;
*)
    echo "unknown action: $ACTION" >&2
    exit 2
    ;;
esac
