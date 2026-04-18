#!/usr/bin/env bash
# install-firecracker.sh — install Firecracker + jailer on the host,
# download a compatible guest kernel, and create the /opt/blaze layout.
#
# Idempotent.

set -euo pipefail

FC_VERSION="${FC_VERSION:-}"   # optional override, else resolve "latest"
BLAZE_ROOT="/opt/blaze"
KERNEL_DIR="$BLAZE_ROOT/kernels"
KERNEL_OUT="$KERNEL_DIR/vmlinux.bin"

echo "[fc] waiting for cloud-init"
sudo cloud-init status --wait >/dev/null || true

echo "[fc] ensuring ubuntu in kvm group"
sudo usermod -aG kvm ubuntu

echo "[fc] creating $BLAZE_ROOT layout"
sudo mkdir -p "$BLAZE_ROOT"/{kernels,rootfs,vms,logs,bin}
sudo chown -R ubuntu:ubuntu "$BLAZE_ROOT"

if [ -z "$FC_VERSION" ]; then
    echo "[fc] resolving latest firecracker release from GitHub"
    FC_VERSION="$(curl -fsSL https://api.github.com/repos/firecracker-microvm/firecracker/releases/latest | jq -r '.tag_name')"
fi
echo "[fc] firecracker version: $FC_VERSION"

ARCH="$(uname -m)"
TARBALL="firecracker-${FC_VERSION}-${ARCH}.tgz"
URL="https://github.com/firecracker-microvm/firecracker/releases/download/${FC_VERSION}/${TARBALL}"

TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT

echo "[fc] downloading $URL"
curl -fsSL -o "$TMP/$TARBALL" "$URL"
tar -xzf "$TMP/$TARBALL" -C "$TMP"

FC_BIN="$(find "$TMP" -type f -name "firecracker-${FC_VERSION}-${ARCH}" | head -n1)"
JAIL_BIN="$(find "$TMP" -type f -name "jailer-${FC_VERSION}-${ARCH}" | head -n1)"

if [ -z "$FC_BIN" ] || [ -z "$JAIL_BIN" ]; then
    echo "[fc] ERROR: could not locate binaries in tarball" >&2
    find "$TMP" -maxdepth 4 -type f >&2
    exit 1
fi

sudo install -m 0755 "$FC_BIN"   /usr/local/bin/firecracker
sudo install -m 0755 "$JAIL_BIN" /usr/local/bin/jailer

echo "[fc] version check:"
/usr/local/bin/firecracker --version

# Guest kernel: use the Firecracker CI artifacts. We try v1.10 bucket first
# (matches v1.10.x Firecracker) and fall back to v1.11 if present.
if [ ! -s "$KERNEL_OUT" ]; then
    echo "[fc] downloading guest kernel"
    KERNEL_CANDIDATES=(
        "https://s3.amazonaws.com/spec.ccfc.min/firecracker-ci/v1.11/x86_64/vmlinux-5.10.225"
        "https://s3.amazonaws.com/spec.ccfc.min/firecracker-ci/v1.10/x86_64/vmlinux-5.10.210"
        "https://s3.amazonaws.com/spec.ccfc.min/firecracker-ci/v1.10/x86_64/vmlinux-5.10.204"
        "https://s3.amazonaws.com/spec.ccfc.min/firecracker-ci/v1.10/x86_64/vmlinux-5.10.186"
    )
    for URL in "${KERNEL_CANDIDATES[@]}"; do
        echo "[fc] trying $URL"
        if curl -fsSL --retry 2 -o "$KERNEL_OUT.tmp" "$URL"; then
            mv "$KERNEL_OUT.tmp" "$KERNEL_OUT"
            break
        fi
        rm -f "$KERNEL_OUT.tmp"
    done
    if [ ! -s "$KERNEL_OUT" ]; then
        echo "[fc] ERROR: no kernel candidate downloaded" >&2
        exit 1
    fi
fi

echo "[fc] kernel at $KERNEL_OUT"
ls -lh "$KERNEL_OUT"

echo "[fc] done"
