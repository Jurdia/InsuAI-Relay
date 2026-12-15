#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
STAGE="${STAGE_DIR:-$ROOT/build/stage}"
DIST="$ROOT/dist"
CTL_BIN="${CTL_BIN:-$ROOT/build/zako-ctl}"
PROXY_BIN="${PROXY_BIN:-${UPSTREAM_DIR:-$ROOT/build/upstream}/target/aarch64-unknown-linux-musl/release/zakoai-proxy}"
CONSOLE_DIR="${CONSOLE_DIR:-${UPSTREAM_DIR:-$ROOT/build/upstream}/web/dist}"
MODULE_VERSION="${MODULE_VERSION:-$(sed -n 's/^version=//p' "$ROOT/module/module.prop" | head -1)}"
MODULE_VERSION_CODE="${MODULE_VERSION_CODE:-}"

if [ -z "$MODULE_VERSION_CODE" ]; then
  MODULE_VERSION_CODE="$(python3 - "$MODULE_VERSION" <<'PY'
import re, sys
v = sys.argv[1].strip().lstrip('v').split('-', 1)[0].split('+', 1)[0]
nums = [int(p) if p.isdigit() else 0 for p in v.split('.')[:3]]
while len(nums) < 3:
    nums.append(0)
print(nums[0] * 10000 + nums[1] * 100 + nums[2])
PY
)"
fi

[ -f "$CTL_BIN" ] || { echo "missing zako-ctl: $CTL_BIN" >&2; exit 1; }
[ -f "$PROXY_BIN" ] || { echo "missing proxy binary: $PROXY_BIN" >&2; exit 1; }
[ -f "$CONSOLE_DIR/index.html" ] || { echo "missing console build: $CONSOLE_DIR" >&2; exit 1; }

rm -rf "$STAGE"
mkdir -p "$STAGE" "$DIST"
cp -a "$ROOT/module/." "$STAGE/"
rm -rf "$STAGE/bin" "$STAGE/console"
mkdir -p "$STAGE/bin" "$STAGE/console"
cp "$CTL_BIN" "$STAGE/bin/zako-ctl"
cp "$PROXY_BIN" "$STAGE/bin/zakoai-proxy"
cp -a "$CONSOLE_DIR/." "$STAGE/console/"
cp "$ROOT/module/bin/zakoctl.sh" "$STAGE/bin/zakoctl.sh"
cp "$ROOT/LICENSE" "$STAGE/LICENSE"
cp "$ROOT/THIRD_PARTY_NOTICES.md" "$STAGE/THIRD_PARTY_NOTICES.md"
cp "$ROOT/THIRD_PARTY_ZakoProxyCLI_LICENSE" "$STAGE/THIRD_PARTY_ZakoProxyCLI_LICENSE"
UPSTREAM_TREE="${UPSTREAM_DIR:-$ROOT/build/upstream}"
if [ -d "$UPSTREAM_TREE/third_party" ]; then
  mkdir -p "$STAGE/licenses"
  while IFS= read -r file; do
    rel="${file#"$UPSTREAM_TREE/third_party/"}"
    mkdir -p "$STAGE/licenses/$(dirname "$rel")"
    cp "$file" "$STAGE/licenses/$rel"
  done < <(find "$UPSTREAM_TREE/third_party" -maxdepth 2 -type f \( -iname '*LICENSE*' -o -iname 'NOTICE*' \))
fi

UPSTREAM_VERSION="$(python3 - "${UPSTREAM_DIR:-$ROOT/build/upstream}/Cargo.toml" <<'PY'
import sys, tomllib
with open(sys.argv[1], 'rb') as f:
    print(tomllib.load(f)['package']['version'])
PY
)"
printf '%s\n' "$UPSTREAM_VERSION" > "$STAGE/VERSION"
sed -i "s/^version=.*/version=$MODULE_VERSION/; s/^versionCode=.*/versionCode=$MODULE_VERSION_CODE/" "$STAGE/module.prop"

find "$STAGE" -type d -exec chmod 0755 {} +
find "$STAGE" -type f -exec chmod 0644 {} +
chmod 0755 "$STAGE"/*.sh "$STAGE/bin/zakoctl.sh" "$STAGE/bin/zako-ctl" "$STAGE/bin/zakoai-proxy"

ZIP_NAME="zakoai-proxy-ksu-${MODULE_VERSION}.zip"
ZIP="$DIST/$ZIP_NAME"
rm -f "$ZIP"
(cd "$STAGE" && zip -qr "$ZIP" . -x '*.DS_Store')
SHA="$(sha256sum "$ZIP" | cut -d' ' -f1)"
printf '%s  %s\n' "$SHA" "$ZIP_NAME" > "$DIST/SHA256SUMS"

if [ -n "${RELEASE_BASE_URL:-}" ]; then
  python3 - "$DIST/update.json" "$MODULE_VERSION" "$MODULE_VERSION_CODE" "${RELEASE_BASE_URL%/}/$ZIP_NAME" "$SHA" "${CHANGELOG:-模块更新}" "$UPSTREAM_VERSION" <<'PY'
import json, sys
out, version, code, url, sha, changelog, upstream = sys.argv[1:]
data = {
    "version": version,
    "versionCode": int(code),
    "upstreamVersion": upstream,
    "url": url,
    "sha256": sha,
    "changelog": changelog,
    "minUpstream": upstream,
}
with open(out, 'w', encoding='utf-8') as f:
    json.dump(data, f, ensure_ascii=False, indent=2)
    f.write('\n')
PY
fi

echo "PASS module package"
echo "  version : $MODULE_VERSION ($MODULE_VERSION_CODE)"
echo "  upstream: $UPSTREAM_VERSION"
echo "  zip     : $ZIP"
echo "  sha256  : $SHA"
unzip -l "$ZIP" | tail -n 12
