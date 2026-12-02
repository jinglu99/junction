#!/usr/bin/env bash
# 组装 native 发行包：junction（内嵌前端，需先 make web）+ 默认版本内核 + 部署文件。
# 用法：scripts/package.sh <amd64|arm64|armv7> <版本号> <输出目录>
set -euo pipefail
arch="${1:?用法：package.sh <amd64|arm64|armv7> <版本号> <输出目录>}"
version="${2:?缺少版本号}"
out="${3:?缺少输出目录}"
root="$(cd "$(dirname "$0")/.." && pwd)"
case "$arch" in
  amd64) goarch=amd64 goarm= ;; arm64) goarch=arm64 goarm= ;; armv7) goarch=arm goarm=7 ;;
  *) echo "不支持的架构：$arch" >&2; exit 1 ;;
esac
[ -f "$root/internal/webui/dist/index.html" ] || { echo "前端尚未构建：先运行 make web" >&2; exit 1; }

name="junction-$version-linux-$arch"
work="$(mktemp -d)"; trap 'rm -rf "$work"' EXIT
dir="$work/$name"
mkdir -p "$dir"
(cd "$root" && CGO_ENABLED=0 GOOS=linux GOARCH=$goarch GOARM=$goarm \
  go build -trimpath -ldflags "-s -w -X main.version=$version" -o "$dir/junction" ./cmd/junction)
"$root/scripts/fetch-kernels.sh" "$arch" "$work/kernels" >/dev/null
cp "$work/kernels/mihomo" "$work/kernels/sing-box" "$root/deploy/kernels.lock" "$dir/"
cp -R "$root/deploy/common" "$root/deploy/native" "$dir/"
mkdir -p "$out"
# 不带 macOS 的扩展属性，否则 Linux 上解压会报一堆警告
COPYFILE_DISABLE=1 tar --no-xattrs -C "$work" -czf "$out/$name.tar.gz" "$name"
echo "$out/$name.tar.gz"
