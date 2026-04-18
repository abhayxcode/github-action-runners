#!/usr/bin/env bash
# stop-vm.sh — tear down a Firecracker VM launched by launch-vm.sh.
# Idempotent: exits 0 even if the VM is already gone.

set -euo pipefail

VM_ID="${1:?need vm-id}"
BLAZE_ROOT=/opt/blaze
VM_DIR="${BLAZE_ROOT}/vms/vm-${VM_ID}"
TAP="tap${VM_ID}"

# Idempotent no-op if already cleaned up
if [ ! -d "$VM_DIR" ] && ! ip link show "$TAP" >/dev/null 2>&1; then
    echo "vm-${VM_ID} already gone"
    exit 0
fi

if [ -f "${VM_DIR}/firecracker.pid" ]; then
    PID=$(cat "${VM_DIR}/firecracker.pid")
    if kill -0 "$PID" 2>/dev/null; then
        echo "[stop-vm] killing firecracker pid=$PID"
        kill "$PID" || true
        sleep 1
        kill -9 "$PID" 2>/dev/null || true
    fi
fi

echo "[stop-vm] removing tap $TAP"
sudo ip link set "$TAP" down 2>/dev/null || true
sudo ip tuntap del dev "$TAP" mode tap 2>/dev/null || true

if [ -d "$VM_DIR" ]; then
    echo "[stop-vm] removing $VM_DIR"
    sudo rm -rf "$VM_DIR"
fi

echo "[stop-vm] done"
