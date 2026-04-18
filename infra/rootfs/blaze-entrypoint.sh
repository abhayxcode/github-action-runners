#!/usr/bin/env bash
# blaze-entrypoint.sh — runs inside the guest as `runner` via systemd.
# Dispatches on registration mode:
#   /etc/blaze-jitconfig    -> on-demand JIT (./run.sh --jitconfig)
#   /etc/blaze-regtoken     -> warm pool: base64 KEY=VALUE bundle
#                              (REGTOKEN, NAME, LABELS, REPO, URL)
#                              -> ./config.sh --ephemeral + ./run.sh
#   neither                 -> idle (sleep infinity)

set -eo pipefail

JIT_FILE=/etc/blaze-jitconfig
REGTOKEN_FILE=/etc/blaze-regtoken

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

echo "[blaze-entrypoint] no $JIT_FILE or $REGTOKEN_FILE — idling"
exec sleep infinity
