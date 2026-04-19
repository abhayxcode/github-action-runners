#!/usr/bin/env bash
# create-snapshot.sh — bake a Firecracker full snapshot of a canonical VM that
# has booted to the point where blaze-entrypoint.sh is polling MMDS for config.
# On resume, resume-snapshot.sh populates MMDS with a fresh regtoken payload.
#
# Usage: create-snapshot.sh <class> <vcpu> <mem_mib>
#
# Output layout:
#   /opt/blaze/snapshots/<class>/
#     mem         (Firecracker memory snapshot)
#     state       (Firecracker VM state snapshot)
#     rootfs.ext4 (read-only base rootfs — resume uses --reflink copy)
#     config.json (original FC config used to boot the canonical VM)
#     ready       (zero-byte marker; presence == snapshot usable)
#
# Exit codes:
#   0  ok, snapshot ready
#   1  bad args or missing inputs
#   2  firecracker / snapshot API failed

set -euo pipefail

CLASS="${1:?need class label (e.g. blaze-ubuntu-x64-2x)}"
VCPU="${2:?need vcpu count}"
MEM_MIB="${3:?need mem mib}"

BLAZE_ROOT=/opt/blaze
ROOTFS_SRC="${BLAZE_ROOT}/rootfs/ubuntu-runner.ext4"
KERNEL="${BLAZE_ROOT}/kernels/vmlinux.bin"

SNAP_DIR="${BLAZE_ROOT}/snapshots/${CLASS}"
# Stable per-class working dir. The snapshot's `state` file embeds the drive
# path, so the rootfs.ext4 must stay at this location forever — resume-snapshot.sh
# loads from here, then PATCH /drives/rootfs redirects FC to the per-VM clone.
VM_ID="snap-${CLASS}"
WORK_DIR="${BLAZE_ROOT}/snapshot-build/${VM_ID}"
TAP="tapsnap$$"
# Bench-safe MAC in the 02:FC:EE reserved range for snapshot-build VMs.
HI=$(printf '%02x' $(( ($$ / 256) & 0xFF )))
LO=$(printf '%02x' $(( $$ & 0xFF )))
MAC="02:FC:EE:EE:${HI}:${LO}"

for f in "$ROOTFS_SRC" "$KERNEL"; do
  [ -f "$f" ] || { echo "missing: $f" >&2; exit 1; }
done

cleanup() {
    set +e
    # Kill firecracker by its unique api-sock path — $FC_PID points at the
    # setsid bash wrapper, and sending TERM to the wrapper leaves the detached
    # firecracker child running, which would then hold the tap + rootfs and
    # break resume-snapshot.sh.
    sudo pkill -9 -f "api-sock $SOCK" 2>/dev/null || true
    sleep 1
    sudo ip link del "$TAP" 2>/dev/null || true
    # Do NOT remove $WORK_DIR — the snapshot state references
    # $WORK_DIR/rootfs.ext4 and resume-snapshot.sh will fail if it's gone.
    # Only wipe the volatile FC bits.
    sudo rm -f "$WORK_DIR/fc.sock" "$WORK_DIR/console.log" 2>/dev/null || true
}
trap cleanup EXIT

sudo mkdir -p "$SNAP_DIR" "$WORK_DIR"
sudo chown ubuntu:ubuntu "$SNAP_DIR" "$WORK_DIR"

# Stage a writable rootfs clone for the canonical VM boot. We'll also save a
# pristine copy of the base rootfs into SNAP_DIR for resume-time reflinks.
sudo cp --reflink=auto "$ROOTFS_SRC" "$WORK_DIR/rootfs.ext4"
sudo chown ubuntu:ubuntu "$WORK_DIR/rootfs.ext4"

# Inject /etc/blaze-mmds marker so blaze-entrypoint.sh blocks on MMDS v1.
MNT=$(mktemp -d)
sudo mount -o loop "$WORK_DIR/rootfs.ext4" "$MNT"
printf 'mmds=1\n' | sudo tee "$MNT/etc/blaze-mmds" > /dev/null
sudo chmod 0644 "$MNT/etc/blaze-mmds"
sudo chown root:root "$MNT/etc/blaze-mmds"
sudo umount "$MNT"
rmdir "$MNT"

# Tap for the canonical VM.
sudo ip link del "$TAP" 2>/dev/null || true
sudo ip tuntap add "$TAP" mode tap user ubuntu
sudo ip link set "$TAP" master blaze-br0
sudo ip link set "$TAP" up

# FC config (same shape as launch-vm.sh but with MMDS enabled on eth0).
cat > "$WORK_DIR/config.json" <<CFG
{
  "boot-source": {
    "kernel_image_path": "$KERNEL",
    "boot_args": "console=ttyS0 reboot=k panic=1 pci=off random.trust_cpu=on root=/dev/vda rw"
  },
  "drives": [{
    "drive_id": "rootfs",
    "path_on_host": "$WORK_DIR/rootfs.ext4",
    "is_root_device": true,
    "is_read_only": false
  }],
  "machine-config": { "vcpu_count": $VCPU, "mem_size_mib": $MEM_MIB, "smt": false },
  "network-interfaces": [{
    "iface_id": "eth0",
    "guest_mac": "$MAC",
    "host_dev_name": "$TAP"
  }],
  "mmds-config": {
    "version": "V1",
    "network_interfaces": ["eth0"]
  }
}
CFG

SOCK="$WORK_DIR/fc.sock"
rm -f "$SOCK" "$WORK_DIR/console.log"

echo "[create-snapshot] booting canonical VM for class=$CLASS"
setsid bash -c "firecracker --api-sock $SOCK --config-file $WORK_DIR/config.json >$WORK_DIR/console.log 2>&1" </dev/null >/dev/null 2>&1 &
FC_PID=$!
disown

# Boot verification (same pattern as launch-vm.sh).
boot_ok=0
for _ in $(seq 1 20); do
    if ! kill -0 "$FC_PID" 2>/dev/null; then
        break
    fi
    if [ -S "$SOCK" ] && \
       curl --silent --max-time 1 --unix-socket "$SOCK" http://localhost/ > /dev/null 2>&1; then
        boot_ok=1
        break
    fi
    sleep 0.25
done
if [ "$boot_ok" -ne 1 ]; then
    echo "firecracker failed to start for snapshot build" >&2
    tail -30 "$WORK_DIR/console.log" >&2 2>/dev/null || true
    exit 2
fi

# Give the guest time to come up: networkd, actions-runner binary loaded,
# blaze-entrypoint.sh reached its MMDS poll loop. 20s is the hardcoded budget
# per spec; if the bake gets faster later this can drop to 10s.
echo "[create-snapshot] waiting 20s for canonical VM to settle into MMDS poll"
sleep 20

# Let the guest's most recent periodic `sync` (from blaze-entrypoint's MMDS
# loop) finish landing on the host backing file before we freeze the VM.
sleep 1

# Pause the VM.
echo "[create-snapshot] pausing VM"
curl --silent --fail --show-error --unix-socket "$SOCK" \
    -X PATCH 'http://localhost/vm' \
    -H 'Content-Type: application/json' \
    -d '{"state":"Paused"}'

# Take a full snapshot.
echo "[create-snapshot] writing snapshot files under $SNAP_DIR"
rm -f "$SNAP_DIR/mem" "$SNAP_DIR/state" "$SNAP_DIR/ready"
curl --silent --fail --show-error --unix-socket "$SOCK" \
    -X PUT 'http://localhost/snapshot/create' \
    -H 'Content-Type: application/json' \
    -d "{\"snapshot_type\":\"Full\",\"snapshot_path\":\"$SNAP_DIR/state\",\"mem_file_path\":\"$SNAP_DIR/mem\"}"

# Flush host page cache for rootfs.ext4 so the reflink copy below sees a
# fully-durable on-disk image, not dirty pages still en route to storage.
sync

# Persist a pristine read-only rootfs copy + the FC config for resume-time use.
sudo cp --reflink=auto "$WORK_DIR/rootfs.ext4" "$SNAP_DIR/rootfs.ext4"
sudo chmod 0444 "$SNAP_DIR/rootfs.ext4"
sudo chown ubuntu:ubuntu "$SNAP_DIR/rootfs.ext4"
cp "$WORK_DIR/config.json" "$SNAP_DIR/config.json"

# Firecracker 1.15.1 does not allow tap/MAC rebind post-snapshot-load (PATCH
# /network-interfaces only accepts rate-limiters). Every resume of this
# snapshot must therefore reuse the canonical TAP name + MAC. Record them for
# resume-snapshot.sh.
cat > "$SNAP_DIR/net-config" <<EOF
TAP=$TAP
MAC=$MAC
EOF

touch "$SNAP_DIR/ready"

echo "[create-snapshot] snapshot ready for class=$CLASS at $SNAP_DIR"
echo "CLASS=$CLASS"
echo "SNAP_DIR=$SNAP_DIR"
