#!/usr/bin/env bash
set -euo pipefail

REPO="${STASHFLOW_REPO:-Alchemist-Aloha/StashFlow}"
VERSION="${1:-${STASHFLOW_VERSION:-latest}}"
OUT_DIR="${2:-${STASHFLOW_OUT_DIR:-ui/stashflow/build}}"

if [ "$VERSION" = "latest" ]; then
  API_URL="https://api.github.com/repos/${REPO}/releases/latest"
else
  API_URL="https://api.github.com/repos/${REPO}/releases/tags/${VERSION}"
fi

AUTH_HEADER=()
TOKEN="${GITHUB_TOKEN:-${GH_TOKEN:-}}"
if [ -n "$TOKEN" ]; then
  AUTH_HEADER=(-H "Authorization: Bearer ${TOKEN}")
fi

echo "Querying ${API_URL}..."
RELEASE_JSON="$(curl -fsSL \
  -H "Accept: application/vnd.github+json" \
  -H "X-GitHub-Api-Version: 2022-11-28" \
  "${AUTH_HEADER[@]}" \
  "$API_URL")"

PARSED="$(RELEASE_JSON="$RELEASE_JSON" python3 - <<'PY'
import json
import os
import sys

data = json.loads(os.environ["RELEASE_JSON"])
tag = data.get("tag_name", "")
release_name = data.get("name", "") or tag
assets = data.get("assets", [])
web_asset = None
for asset in assets:
    name = asset.get("name", "")
    if name.endswith("-web.zip"):
        web_asset = asset
        break

if not web_asset:
    print("ERROR: no *-web.zip asset found in release " + tag, file=sys.stderr)
    sys.exit(1)

print(tag)
print(web_asset["name"])
print(web_asset["browser_download_url"])
print(release_name)
print(web_asset.get("updated_at", ""))
PY
)"

TAG_NAME="$(printf '%s\n' "$PARSED" | sed -n '1p')"
ASSET_NAME="$(printf '%s\n' "$PARSED" | sed -n '2p')"
ASSET_URL="$(printf '%s\n' "$PARSED" | sed -n '3p')"
RELEASE_NAME="$(printf '%s\n' "$PARSED" | sed -n '4p')"
ASSET_UPDATED_AT="$(printf '%s\n' "$PARSED" | sed -n '5p')"

TMP_DIR="$(mktemp -d)"
trap 'rm -rf "$TMP_DIR"' EXIT

ZIP_PATH="${TMP_DIR}/${ASSET_NAME}"
STAGE_DIR="${TMP_DIR}/extracted"
mkdir -p "$STAGE_DIR"

echo "Downloading ${ASSET_NAME} (${TAG_NAME})..."
curl -fsSL -L "${AUTH_HEADER[@]}" -o "$ZIP_PATH" "$ASSET_URL"

echo "Extracting ${ASSET_NAME}..."
unzip -q "$ZIP_PATH" -d "$STAGE_DIR"

if [ ! -f "${STAGE_DIR}/index.html" ]; then
  echo "ERROR: extracted archive does not contain index.html at root" >&2
  exit 1
fi

mkdir -p "$OUT_DIR"
find "$OUT_DIR" -mindepth 1 ! -name '.gitkeep' -exec rm -rf {} +
cp -a "${STAGE_DIR}/." "$OUT_DIR/"
rm -f "${OUT_DIR}/.last_build_id"
touch "${OUT_DIR}/.gitkeep"

echo "Installed StashFlow web UI ${TAG_NAME} (${ASSET_NAME}) into ${OUT_DIR}"

if [ -n "${GITHUB_OUTPUT:-}" ]; then
  echo "stashflow_version=${TAG_NAME}" >> "$GITHUB_OUTPUT"
  echo "stashflow_asset=${ASSET_NAME}" >> "$GITHUB_OUTPUT"
  echo "stashflow_release_name=${RELEASE_NAME}" >> "$GITHUB_OUTPUT"
  echo "stashflow_updated_at=${ASSET_UPDATED_AT}" >> "$GITHUB_OUTPUT"
fi
