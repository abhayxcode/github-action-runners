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
    # FC MMDS returns 501 on a default `Accept: */*` — only application/json or
    # text/plain are accepted. We ask for JSON. Loop budget covers paused-VM
    # wall-clock jumps (guest clock can advance hours on resume).
    PAYLOAD=""
    for i in $(seq 1 3600); do
        RAW=$(curl -sS --max-time 2 -H 'Accept: application/json' http://169.254.169.254/blaze 2>/dev/null || true)
        if [ -n "$RAW" ] && echo "$RAW" | jq -e '.regtoken | length > 0' >/dev/null 2>&1; then
            PAYLOAD="$RAW"; break
        fi
        sleep 1
    done
    if [ -z "$PAYLOAD" ]; then
        echo "[blaze-entrypoint] MMDS poll timed out after 1h" >&2; exit 1
    fi
    REGTOKEN=$(echo "$PAYLOAD" | jq -r .regtoken)
    NAME=$(echo "$PAYLOAD" | jq -r .name)
    LABELS=$(echo "$PAYLOAD" | jq -r .labels)
    URL=$(echo "$PAYLOAD" | jq -r .url)
    ./config.sh --url "$URL" --token "$REGTOKEN" --name "$NAME" --labels "$LABELS" --ephemeral --unattended --disableupdate
    exec ./run.sh
fi

echo "[blaze-entrypoint] no $JIT_FILE or $REGTOKEN_FILE — idling"
exec sleep infinity
