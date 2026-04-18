#!/usr/bin/env bash
# gh-runner-token.sh — mint a GitHub Actions runner registration token via
# GitHub App JWT → installation token → registration-token exchange.
#
# Required env:
#   BLAZE_GH_APP_ID
#   BLAZE_GH_APP_PRIVATE_KEY_PATH  (path to PEM)
#   BLAZE_GH_INSTALLATION_ID
#
# Usage:
#   gh-runner-token.sh <repo-owner/repo-name>
#   gh-runner-token.sh --org <org-name>
#
# Prints JSON: {"token":"...","expires_at":"..."} to stdout.

set -euo pipefail

: "${BLAZE_GH_APP_ID:?set BLAZE_GH_APP_ID}"
: "${BLAZE_GH_APP_PRIVATE_KEY_PATH:?set BLAZE_GH_APP_PRIVATE_KEY_PATH}"
: "${BLAZE_GH_INSTALLATION_ID:?set BLAZE_GH_INSTALLATION_ID}"

TARGET_ARG="${1:?need repo owner/name or --org <name>}"

b64url() {
  openssl base64 -e -A | tr '+/' '-_' | tr -d '='
}

# 1. JWT for the GitHub App
NOW=$(date +%s)
HEADER='{"alg":"RS256","typ":"JWT"}'
PAYLOAD=$(printf '{"iat":%d,"exp":%d,"iss":"%s"}' "$((NOW - 60))" "$((NOW + 540))" "$BLAZE_GH_APP_ID")

H_B64=$(printf '%s' "$HEADER"  | b64url)
P_B64=$(printf '%s' "$PAYLOAD" | b64url)
SIGNING_INPUT="${H_B64}.${P_B64}"
SIG=$(printf '%s' "$SIGNING_INPUT" \
      | openssl dgst -sha256 -sign "$BLAZE_GH_APP_PRIVATE_KEY_PATH" \
      | b64url)
JWT="${SIGNING_INPUT}.${SIG}"

# 2. Exchange JWT for installation access token
INSTALL_TOKEN=$(curl -fsSL -X POST \
  -H "Accept: application/vnd.github+json" \
  -H "Authorization: Bearer $JWT" \
  -H "X-GitHub-Api-Version: 2022-11-28" \
  "https://api.github.com/app/installations/${BLAZE_GH_INSTALLATION_ID}/access_tokens" \
  | jq -r '.token')

if [ -z "$INSTALL_TOKEN" ] || [ "$INSTALL_TOKEN" = "null" ]; then
  echo "failed to get installation token" >&2; exit 1
fi

# 3. Use installation token to mint a runner registration token
if [ "$TARGET_ARG" = "--org" ]; then
  ORG="${2:?need org name}"
  REG_ENDPOINT="https://api.github.com/orgs/${ORG}/actions/runners/registration-token"
else
  REG_ENDPOINT="https://api.github.com/repos/${TARGET_ARG}/actions/runners/registration-token"
fi

curl -fsSL -X POST \
  -H "Accept: application/vnd.github+json" \
  -H "Authorization: Bearer $INSTALL_TOKEN" \
  -H "X-GitHub-Api-Version: 2022-11-28" \
  "$REG_ENDPOINT"
