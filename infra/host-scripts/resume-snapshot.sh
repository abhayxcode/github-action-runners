#!/usr/bin/env bash
# resume-snapshot.sh — resume a pre-captured Firecracker memory snapshot for a
# pool class. Each resume gets a fresh tap + MAC + GH identity (via MMDS).
#
# Usage: resume-snapshot.sh <vm_id> <class> <mmds_payload_base64>
#
# mmds_payload_base64: same base64 KEY=VALUE bundle format used by
# launch-vm.sh --regtoken (REGTOKEN/NAME/LABELS/REPO/URL). We decode it here
# and re-shape it into the {"blaze": {...}} JSON that the guest's MMDS poller
# expects at http://169.254.169.254/blaze.
#
# NOTE: machine-id collision across resumes is a known issue (same snapshot =
# same /etc/machine-id inside the guest). actions-runner does not depend on
# machine-id, so we ignore it for MVP. Out of scope per design.
#
# Exit codes:
#   0  ok — VM_ID/GUEST_IP/MAC/TAP/PID printed on stdout
#   1  bad args or missing snapshot
#   2  firecracker failed to start / snapshot load failed
#   3  DHCP lease never appeared within timeout

set -euo pipefail

VM_ID="${1:?need vm-id}"
CLASS="${2:?need class label}"
MMDS_B64="${3:?need base64 regtoken payload}"

BLAZE_ROOT=/opt/blaze
SNAP_DIR="${BLAZE_ROOT}/snapshots/${CLASS}"

for f in "$SNAP_DIR/ready" "$SNAP_DIR/mem" "$SNAP_DIR/state" "$SNAP_DIR/rootfs.ext4"; do
    [ -f "$f" ] || { echo "missing snapshot artifact: $f" >&2; exit 1; }
done

VM_DIR="${BLAZE_ROOT}/vms/vm-${VM_ID}"
TAP="tap${VM_ID}"

HI=$(printf '%02x' $(( (VM_ID / 256) & 0xFF )))
LO=$(printf '%02x' $(( VM_ID & 0xFF )))
MAC="02:FC:00:00:${HI}:${LO}"

sudo mkdir -p "$VM_DIR"
sudo chown ubuntu:ubuntu "$VM_DIR"

# Reflink-copy the read-only base rootfs into the VM dir.
sudo cp --reflink=auto "$SNAP_DIR/rootfs.ext4" "$VM_DIR/rootfs.ext4"
sudo chmod 0644 "$VM_DIR/rootfs.ext4"
sudo chown ubuntu:ubuntu "$VM_DIR/rootfs.ext4"

# Fresh tap for this VM.
sudo ip link del "$TAP" 2>/dev/null || true
sudo ip tuntap add "$TAP" mode tap user ubuntu
sudo ip link set "$TAP" master blaze-br0
sudo ip link set "$TAP" up

SOCK="$VM_DIR/fc.sock"
rm -f "$SOCK" "$VM_DIR/console.log"

# Start firecracker with *just* the API socket. We need the API live to
# PUT /snapshot/load and friends — cannot use --no-api.
setsid bash -c "firecracker --api-sock $SOCK >$VM_DIR/console.log 2>&1" </dev/null >/dev/null 2>&1 &
FC_PID=$!
echo "$FC_PID" > "$VM_DIR/firecracker.pid"
disown

# Wait for the API socket to come up.
sock_ok=0
for _ in $(seq 1 20); do
    if ! kill -0 "$FC_PID" 2>/dev/null; then
        break
    fi
    if [ -S "$SOCK" ] && \
       curl --silent --max-time 1 --unix-socket "$SOCK" http://localhost/ > /dev/null 2>&1; then
        sock_ok=1
        break
    fi
    sleep 0.1
done
if [ "$sock_ok" -ne 1 ]; then
    echo "firecracker did not come up for resume vm-${VM_ID}" >&2
    tail -30 "$VM_DIR/console.log" >&2 2>/dev/null || true
    sudo ip link del "$TAP" 2>/dev/null || true
    exit 2
fi

api() {
    local method="$1" path="$2" body="${3:-}"
    if [ -n "$body" ]; then
        curl --silent --fail --show-error --unix-socket "$SOCK" \
            -X "$method" "http://localhost$path" \
            -H 'Content-Type: application/json' \
            -d "$body"
    else
        curl --silent --fail --show-error --unix-socket "$SOCK" \
            -X "$method" "http://localhost$path"
    fi
}

# 1) Load the snapshot paused.
api PUT /snapshot/load "$(cat <<JSON
{
  "snapshot_path": "$SNAP_DIR/state",
  "mem_backend": {
    "backend_path": "$SNAP_DIR/mem",
    "backend_type": "File"
  },
  "enable_diff_snapshots": false,
  "resume_vm": false
}
JSON
)"

# 2) Re-bind the saved eth0 to this VM's fresh tap + MAC.
api PATCH /network-interfaces/eth0 "$(cat <<JSON
{
  "iface_id": "eth0",
  "host_dev_name": "$TAP",
  "guest_mac": "$MAC"
}
JSON
)"

# 3) Populate MMDS with the regtoken payload (decoded from the base64 KV
# bundle we share with the regtoken cold-boot path).
RAW=$(printf '%s' "$MMDS_B64" | base64 -d)
get_kv() { printf '%s\n' "$RAW" | awk -F= -v k="$1" '$1==k{sub("^"k"=",""); print; exit}'; }
REGTOKEN=$(get_kv REGTOKEN)
NAME=$(get_kv NAME)
LABELS=$(get_kv LABELS)
URL=$(get_kv URL)

if [ -z "$REGTOKEN" ] || [ -z "$NAME" ] || [ -z "$URL" ]; then
    echo "regtoken payload missing required fields" >&2
    kill "$FC_PID" 2>/dev/null || true
    sudo ip link del "$TAP" 2>/dev/null || true
    exit 2
fi

# Build MMDS JSON with jq to guarantee proper escaping.
MMDS_JSON=$(jq -n \
    --arg regtoken "$REGTOKEN" \
    --arg name "$NAME" \
    --arg labels "$LABELS" \
    --arg url "$URL" \
    '{blaze: {regtoken:$regtoken, name:$name, labels:$labels, url:$url}}')

api PUT /mmds "$MMDS_JSON"

# 4) Resume the VM.
api PATCH /vm '{"state":"Resumed"}'

# 5) Wait for DHCP lease on the new MAC. 10s is plenty post-resume — the guest
# only needs to re-run DHCP on the interface-up event.
GUEST_IP=""
for _ in $(seq 1 10); do
    sleep 1
    if ! kill -0 "$FC_PID" 2>/dev/null; then
        echo "firecracker died during resume wait for vm-${VM_ID}" >&2
        tail -30 "$VM_DIR/console.log" >&2 2>/dev/null || true
        sudo ip link del "$TAP" 2>/dev/null || true
        exit 2
    fi
    GUEST_IP=$(sudo awk -v mac="$MAC" 'tolower($2)==tolower(mac){print $3}' /var/lib/misc/dnsmasq.leases 2>/dev/null | tail -1)
    [ -n "$GUEST_IP" ] && break
done

if [ -z "$GUEST_IP" ]; then
    echo "no DHCP lease for resumed vm-${VM_ID} (MAC $MAC) after 10s" >&2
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
