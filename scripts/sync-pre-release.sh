#!/usr/bin/env bash
# 正式包发布后把 pre-release 更新到这次发布的提交（决策 D37）：能快进就快进，pre-release 上已有新提交时把
# 该提交合并回去，远程没有 pre-release 时新建。不改写历史。在带完整历史的干净检出里执行（CI 用）。
# 用法：scripts/sync-pre-release.sh <分支或提交>
set -euo pipefail

target="${1:?用法：sync-pre-release.sh <分支或提交>}"
git fetch -q origin

if git rev-parse -q --verify origin/pre-release >/dev/null && ! git merge-base --is-ancestor origin/pre-release "$target"; then
  git checkout -q -B sync-pre-release origin/pre-release
  git merge -q --no-edit "$target"
  target=sync-pre-release
fi
git push -q origin "$target:refs/heads/pre-release"
