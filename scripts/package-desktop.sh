#!/usr/bin/env bash
# 在 Mac 上打桌面版 .dmg：junction（内嵌前端，需先 make web）+ 固定版本的 mihomo + Tauri 壳。
# 用法：scripts/package-desktop.sh <arm64|amd64> <版本号> <输出目录>
# 没有开发者证书，只做 ad-hoc 签名：首次打开要在 Finder 里右键 → 打开。
set -euo pipefail
arch="${1:?用法：package-desktop.sh <arm64|amd64> <版本号> <输出目录>}"
version="${2:?缺少版本号}"
out="${3:?缺少输出目录}"
case "$arch" in
  arm64) target=aarch64-apple-darwin ;; amd64) target=x86_64-apple-darwin ;;
  *) echo "不支持的架构：$arch" >&2; exit 1 ;;
esac
[ "$(uname -s)" = Darwin ] || { echo "只能在 macOS 上打桌面版" >&2; exit 1; }
root="$(cd "$(dirname "$0")/.." && pwd)"
[ -f "$root/internal/webui/dist/index.html" ] || { echo "前端尚未构建：先运行 make web" >&2; exit 1; }

# 后面会 cd 到 desktop/，相对路径的输出目录先换成绝对路径
mkdir -p "$out"; out="$(cd "$out" && pwd)"

res="$root/desktop/src-tauri/resources"
work="$(mktemp -d)"; trap 'rm -rf "$work"' EXIT
mkdir -p "$res"
(cd "$root" && CGO_ENABLED=0 GOOS=darwin GOARCH=$arch \
  go build -trimpath -ldflags "-s -w -X main.version=$version" -o "$res/junction" ./cmd/junction)
"$root/scripts/fetch-kernels.sh" "darwin-$arch" "$work/kernels" >/dev/null
cp "$work/kernels/mihomo" "$res/mihomo"

cd "$root/desktop"
npm ci --silent
# 版本号只在打包时注入，仓库里的 tauri.conf.json 保持 0.0.0
build() { npx tauri build --target "$target" --bundles dmg --config "{\"version\":\"${version#v}\"}"; }
# hdiutil 偶尔报“资源忙”（Spotlight 正在索引刚生成的 .app），重试一次即可
build || { sleep 5; build; }
dmg="$(ls "$root/desktop/src-tauri/target/$target/release/bundle/dmg/"*"_${version#v}_"*.dmg)"
cp "$dmg" "$out/junction-$version-macos-$arch.dmg"
echo "$out/junction-$version-macos-$arch.dmg"
