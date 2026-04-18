#!/usr/bin/env bash
# launch-vm.sh — start a Firecracker microVM that auto-registers as a GitHub
# Actions runner.
#
# Two registration modes (Firecracker cmdline is ~4KB max, so both payloads
# are injected into the rootfs clone via loop-mount before boot; blaze-
# entrypoint.sh inside the guest dispatches on which file exists):
#
#   On-demand (JIT):   launch-vm.sh <vm_id> <vcpu> <mem> <jitconfig>
#                      -> writes /etc/blaze-jitconfig
#   Warm pool:         launch-vm.sh <vm_id> <vcpu> <mem> --regtoken <payload>
#                      -> writes /etc/blaze-regtoken
#                      <payload> is base64 of KEY=VALUE lines
#                      (REGTOKEN, NAME, LABELS, REPO, URL).
#
# Exit codes:
#   0  ok, GUEST_IP=... printed on stdout
#   1  bad args or missing inputs
#   2  firecracker failed to boot or died before DHCP
#   3  DHCP lease never appeared within timeout
#
# Prints KEY=VALUE lines on stdout (VM_ID, GUEST_IP, MAC, TAP, PID).

set -euo pipefail

VM_ID="${1:?need vm-id}"
VCPU="${2:-2}"
MEM_MIB="${3:-2048}"
ARG4="${4:?need jitconfig base64 or --regtoken}"

INJECT_MODE="jit"
INJECT_PAYLOAD=""
if [ "$ARG4" = "--regtoken" ]; then
    INJECT_MODE="regtoken"
    INJECT_PAYLOAD="${5:?need regtoken payload}"
else
    INJECT_PAYLOAD="$ARG4"
fi

BLAZE_ROOT=/opt/blaze
ROOTFS_SRC="${BLAZE_ROOT}/rootfs/ubuntu-runner.ext4"
KERNEL="${BLAZE_ROOT}/kernels/vmlinux.bin"

VM_DIR="${BLAZE_ROOT}/vms/vm-${VM_ID}"
TAP="tap${VM_ID}"

HI=$(printf '%02x' $(( (VM_ID / 256) & 0xFF )))
LO=$(printf '%02x' $(( VM_ID & 0xFF )))
MAC="02:FC:00:00:${HI}:${LO}"

for f in "$ROOTFS_SRC" "$KERNEL"; do
  [ -f "$f" ] || { echo "missing: $f" >&2; exit 1; }
done

sudo mkdir -p "$VM_DIR"
sudo chown ubuntu:ubuntu "$VM_DIR"

sudo cp --reflink=auto "$ROOTFS_SRC" "$VM_DIR/rootfs.ext4"
sudo chown ubuntu:ubuntu "$VM_DIR/rootfs.ext4"

# Inject registration material into the rootfs clone. Same loop-mount pattern
# for both modes; only the destination filename differs.
if [ "$INJECT_MODE" = "regtoken" ]; then
    INJECT_DEST="/etc/blaze-regtoken"
else
    INJECT_DEST="/etc/blaze-jitconfig"
fi

MNT=$(mktemp -d)
sudo mount -o loop "$VM_DIR/rootfs.ext4" "$MNT"
printf '%s' "$INJECT_PAYLOAD" | sudo tee "$MNT$INJECT_DEST" > /dev/null
sudo chmod 0644 "$MNT$INJECT_DEST"
sudo chown root:root "$MNT$INJECT_DEST"
sudo umount "$MNT"
rmdir "$MNT"

sudo ip link del "$TAP" 2>/dev/null || true
sudo ip tuntap add "$TAP" mode tap user ubuntu
sudo ip link set "$TAP" master blaze-br0
sudo ip link set "$TAP" up

cat > "$VM_DIR/config.json" <<CFG
{
  "boot-source": {
    "kernel_image_path": "$KERNEL",
    "boot_args": "console=ttyS0 reboot=k panic=1 pci=off random.trust_cpu=on root=/dev/vda rw"
  },
  "drives": [{
    "drive_id": "rootfs",
    "path_on_host": "$VM_DIR/rootfs.ext4",
    "is_root_device": true,
    "is_read_only": false
  }],
  "machine-config": { "vcpu_count": $VCPU, "mem_size_mib": $MEM_MIB, "smt": false },
  "network-interfaces": [{
    "iface_id": "eth0",
    "guest_mac": "$MAC",
    "host_dev_name": "$TAP"
  }]
}
CFG

rm -f "$VM_DIR/fc.sock" "$VM_DIR/console.log"
setsid bash -c "firecracker --api-sock $VM_DIR/fc.sock --config-file $VM_DIR/config.json >$VM_DIR/console.log 2>&1" </dev/null >/dev/null 2>&1 &
FC_PID=$!
echo "$FC_PID" > "$VM_DIR/firecracker.pid"
disown

# --- Boot verification (H1) -------------------------------------------------
# Poll for both: firecracker process alive AND API socket responding.
# If either fails within 5s, Firecracker rejected config or crashed -> fail.
boot_ok=0
for _ in $(seq 1 20); do
    if ! kill -0 "$FC_PID" 2>/dev/null; then
        break
    fi
    if [ -S "$VM_DIR/fc.sock" ] && \
       curl --silent --max-time 1 --unix-socket "$VM_DIR/fc.sock" http://localhost/ > /dev/null 2>&1; then
        boot_ok=1
        break
    fi
    sleep 0.25
done

if [ "$boot_ok" -ne 1 ]; then
    echo "firecracker failed to start for vm-${VM_ID}" >&2
    echo "--- console.log (last 30 lines) ---" >&2
    tail -30 "$VM_DIR/console.log" >&2 2>/dev/null || true
    # Clean up tap + dir so next attempt isn't blocked
    sudo ip link del "$TAP" 2>/dev/null || true
    exit 2
fi

# --- Wait for DHCP lease ----------------------------------------------------
GUEST_IP=""
for _ in $(seq 1 45); do
    sleep 1
    # Make sure firecracker is still alive during this wait
    if ! kill -0 "$FC_PID" 2>/dev/null; then
        echo "firecracker died during DHCP wait for vm-${VM_ID}" >&2
        tail -30 "$VM_DIR/console.log" >&2 2>/dev/null || true
        sudo ip link del "$TAP" 2>/dev/null || true
        exit 2
    fi
    GUEST_IP=$(sudo awk -v mac="$MAC" 'tolower($2)==tolower(mac){print $3}' /var/lib/misc/dnsmasq.leases 2>/dev/null | tail -1)
    [ -n "$GUEST_IP" ] && break
done

if [ -z "$GUEST_IP" ]; then
    echo "no DHCP lease for vm-${VM_ID} (MAC $MAC) after 45s" >&2
    tail -30 "$VM_DIR/console.log" >&2 2>/dev/null || true
    kill "$FC_PID" 2>/dev/null || true
    sudo ip link del "$TAP" 2>/dev/null || true
    exit 3
fi

echo "VM_ID=$VM_ID"
echo "GUEST_IP=$GUEST_IP"
echo "MAC=$MAC"
echo "TAP=$TAP"
echo "PID=$FC_PID"
