#!/usr/bin/env bash
# build-rootfs.sh — bake a minimal Ubuntu 22.04 ext4 rootfs containing
# systemd, openssh-server, and the GitHub Actions runner binary.
#
# Runs on the Firecracker host (Ubuntu 22.04). Requires: docker, mkfs.ext4, mount.
#
# Outputs:
#   /opt/blaze/rootfs/ubuntu-runner.ext4   (~2 GiB)
#
# Idempotent-ish: will overwrite the existing rootfs image if re-run.

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ROOTFS_OUT="${ROOTFS_OUT:-/opt/blaze/rootfs/ubuntu-runner.ext4}"
ROOTFS_SIZE="${ROOTFS_SIZE:-2G}"
IMAGE_TAG="${IMAGE_TAG:-blaze-runner:latest}"
CONTAINER_NAME="blaze-runner-export-$$"
MOUNT_DIR="$(mktemp -d -t blaze-rootfs.XXXXXX)"

cleanup() {
    set +e
    if mountpoint -q "$MOUNT_DIR"; then
        sudo umount "$MOUNT_DIR" || true
    fi
    rmdir "$MOUNT_DIR" 2>/dev/null || true
    docker rm -f "$CONTAINER_NAME" >/dev/null 2>&1 || true
}
trap cleanup EXIT

echo "[build-rootfs] building docker image $IMAGE_TAG"
docker build -t "$IMAGE_TAG" -f "$SCRIPT_DIR/Dockerfile" "$SCRIPT_DIR"

echo "[build-rootfs] creating export container"
docker create --name "$CONTAINER_NAME" "$IMAGE_TAG" /sbin/init >/dev/null

echo "[build-rootfs] allocating $ROOTFS_SIZE image at $ROOTFS_OUT"
sudo mkdir -p "$(dirname "$ROOTFS_OUT")"
sudo rm -f "$ROOTFS_OUT"
sudo truncate -s "$ROOTFS_SIZE" "$ROOTFS_OUT"
sudo mkfs.ext4 -F -L blaze-root "$ROOTFS_OUT" >/dev/null

echo "[build-rootfs] mounting image"
sudo mount -o loop "$ROOTFS_OUT" "$MOUNT_DIR"

echo "[build-rootfs] exporting container filesystem into image"
docker export "$CONTAINER_NAME" | sudo tar -xC "$MOUNT_DIR" \
    --exclude='.dockerenv' \
    --exclude='dev/*' \
    --exclude='proc/*' \
    --exclude='sys/*'

echo "[build-rootfs] seeding runner authorized_keys from host"
HOST_KEYS="${AUTHORIZED_KEYS_SRC:-$HOME/.ssh/authorized_keys}"
if [ -f "$HOST_KEYS" ]; then
    sudo install -d -m 700 -o 1000 -g 1000 "$MOUNT_DIR/home/runner/.ssh"
    sudo install -m 600 -o 1000 -g 1000 "$HOST_KEYS" "$MOUNT_DIR/home/runner/.ssh/authorized_keys"
    echo "[build-rootfs] seeded $(wc -l <"$HOST_KEYS") keys"
else
    echo "[build-rootfs] WARN: $HOST_KEYS missing; SSH will be unusable"
fi

echo "[build-rootfs] ensuring /etc/resolv.conf symlink resolves"
sudo ln -sf /run/systemd/resolve/stub-resolv.conf "$MOUNT_DIR/etc/resolv.conf"

echo "[build-rootfs] making sure /etc/machine-id is empty (regen on first boot)"
sudo truncate -s 0 "$MOUNT_DIR/etc/machine-id" || true

echo "[build-rootfs] syncing + unmounting"
sync
sudo umount "$MOUNT_DIR"

echo "[build-rootfs] done: $ROOTFS_OUT"
ls -lh "$ROOTFS_OUT"
