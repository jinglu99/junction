#!/usr/bin/env bash
# 下载并校验固定版本的 zashboard，解压到指定目录（make web 会放进 internal/webui/dist/ui）。
# 用法：scripts/fetch-zashboard.sh <输出目录>
set -euo pipefail
out="${1:?缺少输出目录}"
root="$(cd "$(dirname "$0")/.." && pwd)"
# shellcheck source=/dev/null
source "$root/deploy/ui.lock"
sha256() { if command -v sha256sum >/dev/null; then sha256sum "$1" | cut -d' ' -f1; else shasum -a 256 "$1" | cut -d' ' -f1; fi; }

tmp="$(mktemp -d)"; trap 'rm -rf "$tmp"' EXIT
curl -fsSL --retry 3 -o "$tmp/z.zip" "https://github.com/Zephyruso/zashboard/releases/download/${ZASHBOARD_VERSION}/dist-no-fonts.zip"
got="$(sha256 "$tmp/z.zip")"
if [ "$got" != "$ZASHBOARD_SHA256" ]; then
  echo "校验失败：zashboard ${ZASHBOARD_VERSION}" >&2; echo "  期望 $ZASHBOARD_SHA256" >&2; echo "  实际 $got" >&2; exit 1
fi
unzip -q "$tmp/z.zip" -d "$tmp/x"
rm -rf "$out"; mkdir -p "$out"
cp -R "$tmp/x/dist/." "$out/"
echo "已下载 zashboard ${ZASHBOARD_VERSION} 到 $out"
