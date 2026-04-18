#!/usr/bin/env bash
# install-docker.sh — installs Docker on the bare-metal host.
# Required by build-rootfs.sh (uses `docker export`). Idempotent.

set -euo pipefail

if command -v docker >/dev/null 2>&1; then
    echo "[docker] already installed: $(docker --version)"
    exit 0
fi

echo "[docker] installing via apt"
export DEBIAN_FRONTEND=noninteractive
sudo apt-get update >/dev/null
sudo apt-get install -yq docker.io >/dev/null

sudo systemctl enable --now docker

docker --version
echo "[docker] done"
