#!/usr/bin/env bash
# 下载并校验固定版本的 mihomo 与 sing-box，输出到指定目录。
# 用法：scripts/fetch-kernels.sh <amd64|arm64|armv7|darwin-amd64|darwin-arm64> <输出目录>
# 不带系统前缀的架构表示 Linux；darwin-* 只用于本地测试。
set -euo pipefail

arch="${1:?用法：fetch-kernels.sh <amd64|arm64|armv7|darwin-amd64|darwin-arm64> <输出目录>}"
out="${2:?缺少输出目录}"
case "$arch" in
  amd64|arm64|armv7) os=linux; cpu="$arch" ;;
  darwin-amd64|darwin-arm64) os=darwin; cpu="${arch#darwin-}" ;;
  *) echo "不支持的架构：$arch" >&2; exit 1 ;;
esac
key="${arch//-/_}"

root="$(cd "$(dirname "$0")/.." && pwd)"
# shellcheck source=/dev/null
source "$root/deploy/kernels.lock"

sha256() { if command -v sha256sum >/dev/null; then sha256sum "$1" | cut -d' ' -f1; else shasum -a 256 "$1" | cut -d' ' -f1; fi; }

fetch() {
  local url="$1" file="$2" want="$3"
  curl -fsSL --retry 3 -o "$file" "$url"
  local got; got="$(sha256 "$file")"
  if [ "$got" != "$want" ]; then
    echo "校验失败：$url" >&2; echo "  期望 $want" >&2; echo "  实际 $got" >&2; exit 1
  fi
}

mkdir -p "$out"
tmp="$(mktemp -d)"; trap 'rm -rf "$tmp"' EXIT

# Linux amd64 用 compatible 版（x86-64-v1）：默认版本要求 AVX2，在不少小主机上无法启动（决策 D32）。
m_cpu="$cpu"
[ "$os/$cpu" = linux/amd64 ] && m_cpu=amd64-compatible
m_sha="MIHOMO_SHA256_${key}"
fetch "https://github.com/MetaCubeX/mihomo/releases/download/${MIHOMO_VERSION}/mihomo-${os}-${m_cpu}-${MIHOMO_VERSION}.gz" "$tmp/mihomo.gz" "${!m_sha}"
gunzip -c "$tmp/mihomo.gz" > "$out/mihomo"
# 上一个版本保留原始发布文件：端到端测试的假 GitHub 用它演示“更新到另一个真实版本”
p_sha="MIHOMO_PREVIOUS_SHA256_${key}"
fetch "https://github.com/MetaCubeX/mihomo/releases/download/${MIHOMO_PREVIOUS_VERSION}/mihomo-${os}-${m_cpu}-${MIHOMO_PREVIOUS_VERSION}.gz" "$tmp/mihomo-previous.gz" "${!p_sha}"
cp "$tmp/mihomo-previous.gz" "$out/mihomo-previous.gz"

s_sha="SINGBOX_SHA256_${key}"
fetch "https://github.com/SagerNet/sing-box/releases/download/v${SINGBOX_VERSION}/sing-box-${SINGBOX_VERSION}-${os}-${cpu}.tar.gz" "$tmp/sing-box.tar.gz" "${!s_sha}"
tar -xzf "$tmp/sing-box.tar.gz" -C "$tmp"
cp "$tmp/sing-box-${SINGBOX_VERSION}-${os}-${cpu}/sing-box" "$out/sing-box"

chmod +x "$out/mihomo" "$out/sing-box"
echo "已下载 mihomo ${MIHOMO_VERSION}（另有 ${MIHOMO_PREVIOUS_VERSION} 的发布文件）、sing-box ${SINGBOX_VERSION}（${os}/${cpu}）到 $out"
