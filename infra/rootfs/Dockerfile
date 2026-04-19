FROM ubuntu:22.04

ENV DEBIAN_FRONTEND=noninteractive
ENV LANG=C.UTF-8

# Base packages needed for a bootable microVM + runner
RUN apt-get update && apt-get install -y --no-install-recommends \
        systemd systemd-sysv \
        udev \
        openssh-server \
        ca-certificates \
        curl \
        git \
        tar \
        jq \
        sudo \
        iproute2 \
        iputils-ping \
        net-tools \
        dbus \
        kmod \
        chrony \
        libicu70 \
        liblttng-ust1 \
        libkrb5-3 \
        zlib1g \
        locales \
        tzdata \
    && rm -rf /var/lib/apt/lists/*

# Create runner user with NOPASSWD sudo
RUN useradd -m -s /bin/bash -G sudo runner \
    && echo 'runner ALL=(ALL) NOPASSWD:ALL' > /etc/sudoers.d/runner \
    && chmod 0440 /etc/sudoers.d/runner \
    && mkdir -p /home/runner/.ssh \
    && chmod 700 /home/runner/.ssh \
    && chown -R runner:runner /home/runner/.ssh

# Download + extract latest GitHub Actions runner (linux-x64)
# We fetch the latest version at build time rather than pinning.
ARG RUNNER_VERSION
RUN set -eux; \
    if [ -z "${RUNNER_VERSION:-}" ]; then \
        RUNNER_VERSION="$(curl -fsSL https://api.github.com/repos/actions/runner/releases/latest | jq -r '.tag_name' | sed 's/^v//')"; \
    fi; \
    echo "Installing actions/runner v${RUNNER_VERSION}"; \
    mkdir -p /home/runner/actions-runner; \
    cd /home/runner/actions-runner; \
    curl -fsSL -o runner.tar.gz \
        "https://github.com/actions/runner/releases/download/v${RUNNER_VERSION}/actions-runner-linux-x64-${RUNNER_VERSION}.tar.gz"; \
    tar xzf runner.tar.gz; \
    rm -f runner.tar.gz; \
    chown -R runner:runner /home/runner/actions-runner; \
    echo "${RUNNER_VERSION}" > /home/runner/actions-runner/.version

# Enable systemd-networkd (DHCP on eth0) + systemd-resolved + ssh
# /etc/resolv.conf symlink is written post-extraction by build-rootfs.sh
# (can't modify here — Docker bind-mounts /etc/resolv.conf read-only)
RUN systemctl enable systemd-networkd \
    && systemctl enable systemd-resolved \
    && systemctl enable ssh \
    && systemctl enable chrony

# Install blaze auto-register entrypoint (reads /proc/cmdline for JIT config)
COPY blaze-entrypoint.sh /usr/local/bin/blaze-entrypoint.sh
COPY blaze-runner.service /etc/systemd/system/blaze-runner.service
RUN chmod +x /usr/local/bin/blaze-entrypoint.sh \
    && systemctl enable blaze-runner.service

# systemd-networkd config: DHCP on any ethernet iface
RUN mkdir -p /etc/systemd/network
COPY 20-eth.network /etc/systemd/network/20-eth.network

# Minimal sshd config — permit the runner user via key auth
RUN mkdir -p /etc/ssh && \
    sed -i 's/^#*PasswordAuthentication.*/PasswordAuthentication no/' /etc/ssh/sshd_config && \
    sed -i 's/^#*PermitRootLogin.*/PermitRootLogin no/' /etc/ssh/sshd_config && \
    sed -i 's/^#*PubkeyAuthentication.*/PubkeyAuthentication yes/' /etc/ssh/sshd_config

# /etc/fstab: root is already mounted by kernel; add /tmp tmpfs
RUN printf '%s\n' \
    '# /etc/fstab' \
    '/dev/vda / ext4 defaults 0 1' \
    'tmpfs /tmp tmpfs defaults,nosuid,nodev 0 0' \
    > /etc/fstab

# Machine ID will be generated on first boot
RUN rm -f /etc/machine-id /var/lib/dbus/machine-id \
    && touch /etc/machine-id

# Set hostname default
RUN echo 'blaze-runner' > /etc/hostname
