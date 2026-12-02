#!/usr/bin/env bash
# 按分支算出这次要发布的版本号（决策 D37）。在带完整历史和标签的检出里执行（CI 用 fetch-depth: 0）。
#   main         上一个正式版小版本 +1；当前提交已有正式版标签则沿用（重跑不跳号）
#   pre-release  上一个正式版小版本 +1 再加 -rc.<序号>，序号 = 该版本号下已有的最大序号 + 1；
#                当前提交已有 rc 标签则沿用；当前提交本身就是正式版则不输出（不需要测试包）
# 用法：scripts/next-version.sh <main|pre-release>    只输出一行版本号
set -euo pipefail

channel="${1:?用法：next-version.sh <main|pre-release>}"
case "$channel" in main|pre-release) ;; *) echo "未知分支：$channel（只能是 main 或 pre-release）" >&2; exit 1 ;; esac
# 浅克隆里看不到完整标签，每次都会算出同一个版本号
[ "$(git rev-parse --is-shallow-repository)" = false ] || { echo "浅克隆看不到完整标签，需要完整的检出（CI 用 fetch-depth: 0）" >&2; exit 1; }

stable_re='^v[0-9]+\.[0-9]+\.[0-9]+$'
rc_re='-rc\.[0-9]+$'

# 最新的正式版标签；没有则为空
latest_stable() {
  local t latest=""
  for t in $(git tag -l --sort=v:refname); do
    [[ "$t" =~ $stable_re ]] && latest="$t"
  done
  echo "$latest"
}

# 小版本 +1：v0.9.0 → v0.10.0；还没有正式版时从 v0.1.0 起
next_stable() {
  local v="${1#v}" major minor
  IFS=. read -r major minor _ <<< "${v:-0.0.0}"
  echo "v$((10#$major)).$((10#$minor + 1)).0"
}

# 当前提交上符合 $1 的标签；没有则返回非 0
tag_at_head() {
  local t
  for t in $(git tag --points-at HEAD); do
    [[ "$t" =~ $1 ]] && { echo "$t"; return 0; }
  done
  return 1
}

stable="$(latest_stable)"
case "$channel" in
  main)
    version="$(tag_at_head "$stable_re" || next_stable "$stable")"
    ;;
  pre-release)
    # 刚从 main 更新过来、还没改动时不重复打包
    if tag_at_head "$stable_re" >/dev/null; then exit 0; fi
    base="$(next_stable "$stable")"
    n="$(git tag -l | sed -nE "s/^${base//./\\.}-rc\.([0-9]+)$/\1/p" | sort -n | tail -1)"
    version="$(tag_at_head "$rc_re" || echo "$base-rc.$((10#${n:-0} + 1))")"
    ;;
esac
echo "$version"
