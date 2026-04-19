#!/usr/bin/env bash
# blaze-entrypoint.sh — runs inside the guest as `runner` via systemd.
# Dispatches on registration mode:
#   /etc/blaze-jitconfig    -> on-demand JIT (./run.sh --jitconfig)
#   /etc/blaze-regtoken     -> warm pool: base64 KEY=VALUE bundle
#                              (REGTOKEN, NAME, LABELS, REPO, URL)
#                              -> ./config.sh --ephemeral + ./run.sh
#   /etc/blaze-mmds         -> snapshot-resumed pool member: block on MMDS v1
#                              at http://169.254.169.254/blaze until a JSON
#                              payload with {regtoken,name,labels,url} arrives
#                              -> ./config.sh --ephemeral + ./run.sh
#   neither                 -> idle (sleep infinity)

set -eo pipefail

JIT_FILE=/etc/blaze-jitconfig
REGTOKEN_FILE=/etc/blaze-regtoken
MMDS_MARKER=/etc/blaze-mmds

cd /home/runner/actions-runner

if [ -s "$JIT_FILE" ]; then
    JIT="$(cat "$JIT_FILE")"
    echo "[blaze-entrypoint] loaded JIT config (${#JIT} chars), starting runner"
    exec ./run.sh --jitconfig "$JIT"
fi

if [ -s "$REGTOKEN_FILE" ]; then
    echo "[blaze-entrypoint] loaded regtoken payload, configuring ephemeral runner"
    RAW="$(base64 -d "$REGTOKEN_FILE")"
    REGTOKEN=$(printf '%s\n' "$RAW" | awk -F= '$1=="REGTOKEN"{sub(/^REGTOKEN=/,""); print; exit}')
    NAME=$(printf '%s\n'     "$RAW" | awk -F= '$1=="NAME"{sub(/^NAME=/,""); print; exit}')
    LABELS=$(printf '%s\n'   "$RAW" | awk -F= '$1=="LABELS"{sub(/^LABELS=/,""); print; exit}')
    URL=$(printf '%s\n'      "$RAW" | awk -F= '$1=="URL"{sub(/^URL=/,""); print; exit}')

    if [ -z "$REGTOKEN" ] || [ -z "$NAME" ] || [ -z "$URL" ]; then
        echo "[blaze-entrypoint] regtoken payload missing required fields" >&2
        exit 1
    fi

    ./config.sh \
        --url "$URL" \
        --token "$REGTOKEN" \
        --name "$NAME" \
        --labels "$LABELS" \
        --ephemeral \
        --unattended \
        --disableupdate
    exec ./run.sh
fi

if [ -f "$MMDS_MARKER" ]; then
    echo "[blaze-entrypoint] MMDS mode — polling 169.254.169.254 for config"
    # Post-snapshot-resume: ARP + DHCP lease + any open sockets are frozen
    # from the canonical VM. Systemd unit's ExecStartPre fired pre-snapshot
    # and won't re-run on resume, so we flush here inside the already-running
    # entrypoint. Link bounce forces networkd to redo DHCP with a fresh lease.
    sudo ip -family inet  neigh flush all 2>/dev/null || true
    sudo ip -family inet6 neigh flush all 2>/dev/null || true
    sudo ip link set eth0 down 2>/dev/null || true
    sleep 0.2
    sudo ip link set eth0 up   2>/dev/null || true
    # Re-add on-link route to FC MMDS (dropped on link bounce).
    sudo ip route replace 169.254.169.254/32 dev eth0 scope link 2>/dev/null || true
    # Paused-VM wall clock is frozen at snapshot time; on resume the guest
    # clock lags host by pause-duration. GH broker session tokens use
    # timestamps and reject stale ones → broker shows runner offline even
    # after TCP establishes. `chronyc -a makestep` forces an immediate step
    # rather than slew, before config.sh mints any tokens.
    echo "[blaze-entrypoint] clock pre-NTP: $(date -u)"
    sudo chronyc -a makestep >/dev/null 2>&1 || true
    sleep 1
    echo "[blaze-entrypoint] clock post-NTP: $(date -u)"
    PAYLOAD=""
    for i in $(seq 1 3600); do
        RAW=$(curl -sS --max-time 2 -H 'Accept: application/json' http://169.254.169.254/blaze 2>/dev/null || true)
        if [ -n "$RAW" ] && echo "$RAW" | jq -e '.regtoken | length > 0' >/dev/null 2>&1; then
            PAYLOAD="$RAW"; break
        fi
        # Periodic guest-side flush so create-snapshot.sh's pause catches a clean
        # ext4 on the host-side backing file — avoids block-bitmap checksum drift.
        [ $((i % 5)) -eq 0 ] && sudo sync 2>/dev/null || true
        sleep 1
    done
    if [ -z "$PAYLOAD" ]; then
        echo "[blaze-entrypoint] MMDS poll timed out after 1h" >&2; exit 1
    fi
    # Re-step clock AFTER payload arrives. The pre-loop step ran inside the
    # canonical VM pre-snapshot; on resume the guest wall-clock is frozen at
    # pause time, so `run.sh`'s broker JWT carries a timestamp minutes-to-hours
    # stale — broker rejects the session and the runner exits "registration
    # deleted". Step here so config.sh + run.sh see real time.
    echo "[blaze-entrypoint] clock pre-resume-NTP: $(date -u)"
    sudo chronyc -a makestep >/dev/null 2>&1 || true
    sleep 1
    echo "[blaze-entrypoint] clock post-resume-NTP: $(date -u)"
    REGTOKEN=$(echo "$PAYLOAD" | jq -r .regtoken)
    NAME=$(echo "$PAYLOAD" | jq -r .name)
    LABELS=$(echo "$PAYLOAD" | jq -r .labels)
    URL=$(echo "$PAYLOAD" | jq -r .url)
    ./config.sh --url "$URL" --token "$REGTOKEN" --name "$NAME" --labels "$LABELS" --ephemeral --unattended --disableupdate
    exec ./run.sh
fi

echo "[blaze-entrypoint] no $JIT_FILE or $REGTOKEN_FILE — idling"
exec sleep infinity
