#!/usr/bin/env bash
# setup-networking.sh — host-side networking for Firecracker microVMs.
#
#   - IPv4 forwarding (persistent via /etc/sysctl.d/99-blaze.conf)
#   - Bridge blaze-br0 @ 172.16.0.1/24
#   - MASQUERADE for 172.16.0.0/24 out the primary uplink iface
#   - Persist iptables via iptables-persistent (netfilter-persistent)
#
# Idempotent.

set -euo pipefail

BRIDGE="blaze-br0"
BRIDGE_CIDR="172.16.0.1/24"
SUBNET="172.16.0.0/24"

echo "[net] detecting primary uplink iface"
UPLINK="$(ip -o -4 route show default | awk '{print $5; exit}')"
if [ -z "$UPLINK" ]; then
    echo "[net] ERROR: could not detect default route iface" >&2
    exit 1
fi
echo "[net] uplink = $UPLINK"

echo "[net] enabling ip forwarding"
sudo tee /etc/sysctl.d/99-blaze.conf >/dev/null <<EOF
net.ipv4.ip_forward = 1
net.ipv4.conf.all.forwarding = 1
EOF
sudo sysctl --system >/dev/null

echo "[net] creating bridge $BRIDGE"
if ! ip link show "$BRIDGE" >/dev/null 2>&1; then
    sudo ip link add name "$BRIDGE" type bridge
fi
# assign IP if not already set
if ! ip -4 addr show dev "$BRIDGE" | grep -q "${BRIDGE_CIDR%/*}/"; then
    sudo ip addr add "$BRIDGE_CIDR" dev "$BRIDGE"
fi
sudo ip link set "$BRIDGE" up

# Ensure bridge comes back after reboot via systemd-networkd
echo "[net] persisting bridge config for systemd-networkd"
sudo tee /etc/systemd/network/10-blaze-br0.netdev >/dev/null <<EOF
[NetDev]
Name=$BRIDGE
Kind=bridge
EOF
sudo tee /etc/systemd/network/11-blaze-br0.network >/dev/null <<EOF
[Match]
Name=$BRIDGE

[Network]
Address=$BRIDGE_CIDR
ConfigureWithoutCarrier=yes
IPForward=ipv4
EOF

echo "[net] installing iptables rules"
# POSTROUTING masquerade
if ! sudo iptables -t nat -C POSTROUTING -s "$SUBNET" -o "$UPLINK" -j MASQUERADE 2>/dev/null; then
    sudo iptables -t nat -A POSTROUTING -s "$SUBNET" -o "$UPLINK" -j MASQUERADE
fi
# Forwarding: allow bridge <-> uplink
if ! sudo iptables -C FORWARD -i "$BRIDGE" -o "$UPLINK" -j ACCEPT 2>/dev/null; then
    sudo iptables -A FORWARD -i "$BRIDGE" -o "$UPLINK" -j ACCEPT
fi
if ! sudo iptables -C FORWARD -i "$UPLINK" -o "$BRIDGE" -m conntrack --ctstate RELATED,ESTABLISHED -j ACCEPT 2>/dev/null; then
    sudo iptables -A FORWARD -i "$UPLINK" -o "$BRIDGE" -m conntrack --ctstate RELATED,ESTABLISHED -j ACCEPT
fi

echo "[net] persisting iptables rules"
sudo mkdir -p /etc/iptables
sudo iptables-save | sudo tee /etc/iptables/rules.v4 >/dev/null
if systemctl list-unit-files | grep -q netfilter-persistent; then
    sudo systemctl enable --now netfilter-persistent >/dev/null 2>&1 || true
fi

# --- dnsmasq (guest DHCP on blaze-br0) -------------------------------------
# Without this, guest VMs never get an IP and launch-vm.sh exits with "no DHCP
# lease" after 45s. port=0 disables DNS serving — systemd-resolved still owns
# 127.0.0.53 on the host.
echo "[net] installing dnsmasq for guest DHCP"
export DEBIAN_FRONTEND=noninteractive
# conntrack(8) CLI used by resume-snapshot.sh to flush stale NAT entries.
sudo apt-get install -yq dnsmasq conntrack >/dev/null
sudo tee /etc/dnsmasq.d/blaze.conf >/dev/null <<EOF
interface=$BRIDGE
bind-interfaces
except-interface=lo
dhcp-range=172.16.0.100,172.16.0.250,12h
dhcp-option=3,172.16.0.1
dhcp-option=6,1.1.1.1,8.8.8.8
dhcp-leasefile=/var/lib/misc/dnsmasq.leases
port=0
log-dhcp
EOF
sudo systemctl enable dnsmasq >/dev/null 2>&1 || true
sudo systemctl restart dnsmasq
sudo systemctl is-active dnsmasq

echo "[net] uplink=$UPLINK bridge=$BRIDGE cidr=$BRIDGE_CIDR"
ip -br addr show "$BRIDGE"
sudo iptables -t nat -L POSTROUTING -nv | sed -n '1,5p'
