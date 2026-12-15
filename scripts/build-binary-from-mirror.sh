#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
MIRROR="$ROOT/upstream"
BUILD="$ROOT/build/upstream"
MODULE_VERSION="${MODULE_VERSION:-v1.0.5}"
RELEASE_BASE_URL="${RELEASE_BASE_URL:?RELEASE_BASE_URL is required}"
CHANGELOG="${CHANGELOG:-自动构建：上游镜像源码二进制包}"
USE_CROSS="${USE_CROSS:-0}"
DIST="$ROOT/dist"
export PATH="$HOME/.cargo/bin:$PATH"

[ -f "$MIRROR/Cargo.toml" ] || { echo "missing upstream mirror: $MIRROR" >&2; exit 1; }
rm -rf "$BUILD" "$DIST"
mkdir -p "$BUILD" "$DIST"
cp -a "$MIRROR/." "$BUILD/"
rm -rf "$BUILD/.git" "$BUILD/target" "$BUILD/web/node_modules" "$BUILD/node_modules"
git -C "$BUILD" init -q
git -C "$BUILD" apply "$ROOT/patches/0001-android-dns.patch"
rm -rf "$BUILD/.git"

if [ "$USE_CROSS" != "1" ]; then
  USE_CROSS="${USE_CROSS:-0}"
if [ "$USE_CROSS" != "1" ]; then
  mkdir -p "$BUILD/.cargo"
  cat > "$BUILD/.cargo/config.toml" <<'CARGO'
[target.aarch64-unknown-linux-musl]
linker = "musl-gcc"
rustflags = ["-C", "target-feature=+crt-static"]
CARGO

  if [ "$(uname -m)" = "aarch64" ] || [ "$(uname -m)" = "arm64" ]; then
    MUSL_CC="${MUSL_CC:-musl-gcc}"
    MUSL_LD="${MUSL_LD:-musl-gcc}"
  else
    CROSS_DIR="$ROOT/build/aarch64-linux-musl-cross"
    if [ ! -x "$CROSS_DIR/bin/aarch64-linux-musl-gcc" ]; then
      curl -fL --retry 3 --connect-timeout 20 -o "$ROOT/build/aarch64-linux-musl-cross.tgz" https://musl.cc/aarch64-linux-musl-cross.tgz
      tar -xzf "$ROOT/build/aarch64-linux-musl-cross.tgz" -C "$ROOT/build"
    fi
    MUSL_CC="$CROSS_DIR/bin/aarch64-linux-musl-gcc"
    MUSL_LD="$CROSS_DIR/bin/aarch64-linux-musl-gcc"
    sed -i "s#linker = \"musl-gcc\"#linker = \"$MUSL_LD\"#" "$BUILD/.cargo/config.toml"
  fi
fi

(cd "$BUILD/web" && npm ci --no-audit --no-fund && npm run build)
if [ "$USE_CROSS" = "1" ]; then
  (cd "$BUILD" && cross build --locked --release --target aarch64-unknown-linux-musl)
else
  (
    cd "$BUILD"
    CC_aarch64_unknown_linux_musl="$MUSL_CC" \
    CARGO_TARGET_AARCH64_UNKNOWN_LINUX_MUSL_LINKER="$MUSL_LD" \
    cargo build --locked --release --target aarch64-unknown-linux-musl
  )
fi

UPSTREAM_VERSION="$(python3 - "$BUILD/Cargo.toml" <<'PY'
import sys, tomllib
print(tomllib.load(open(sys.argv[1], 'rb'))['package']['version'])
PY
)"
BUNDLE="$DIST/binary"
mkdir -p "$BUNDLE"
cp "$BUILD/target/aarch64-unknown-linux-musl/release/zakoai-proxy" "$BUNDLE/zakoai-proxy"
cp -a "$BUILD/web/dist" "$BUNDLE/console"
printf '%s\n' "$UPSTREAM_VERSION" > "$BUNDLE/VERSION"
chmod 755 "$BUNDLE/zakoai-proxy"
(cd "$BUNDLE" && zip -qr "$DIST/zakoai-proxy-binary-${MODULE_VERSION}.zip" .)
SHA="$(sha256sum "$DIST/zakoai-proxy-binary-${MODULE_VERSION}.zip" | cut -d' ' -f1)"
python3 - "$DIST/binary.json" "$UPSTREAM_VERSION" "${RELEASE_BASE_URL%/}/zakoai-proxy-binary-${MODULE_VERSION}.zip" "$SHA" "$CHANGELOG" <<'PY'
import json, sys
out, upstream, url, sha, changelog = sys.argv[1:]
data = {
    "mode": "binary",
    "upstreamVersion": upstream,
    "url": url,
    "sha256": sha,
    "changelog": changelog,
}
with open(out, "w", encoding="utf-8") as f:
    json.dump(data, f, ensure_ascii=False, indent=2)
    f.write("\n")
PY
echo "PASS binary bundle"
echo "  upstream: $UPSTREAM_VERSION"
echo "  bundle  : $DIST/zakoai-proxy-binary-${MODULE_VERSION}.zip"
echo "  sha256  : $SHA"
