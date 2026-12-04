#!/usr/bin/env bash
# 在测试机上验证 KernelController 的 systemd 实现。
# 测试机由 JUNCTION_TEST_HOST（user@host，SSH 密钥 + 免密 sudo）指定，可写在仓库根目录 .env。
# 只安装一个临时 unit junction-test-kernel.service（不碰网络），结束时一定删除。
set -euo pipefail

root="$(cd "$(dirname "$0")/../.." && pwd)"
[ -f "$root/.env" ] && { set -a; . "$root/.env"; set +a; }
host="${JUNCTION_TEST_HOST:?未设置 JUNCTION_TEST_HOST}"
unit=junction-test-kernel.service
remote="/tmp/junction-test-$$"

case "$(ssh -o BatchMode=yes "$host" uname -m)" in
  x86_64) goarch=amd64 ;; aarch64) goarch=arm64 ;; armv7l) goarch=arm ;;
  *) echo "不支持的架构" >&2; exit 1 ;;
esac

tmp="$(mktemp -d)"
cleanup() {
  ssh -o BatchMode=yes "$host" "sudo systemctl stop $unit 2>/dev/null; sudo rm -f /etc/systemd/system/$unit; sudo systemctl daemon-reload; rm -rf $remote" || true
  rm -rf "$tmp"
}
trap cleanup EXIT

(cd "$root" && GOOS=linux GOARCH=$goarch GOARM=7 CGO_ENABLED=0 go test -c -tags systemd -o "$tmp/controller.test" ./internal/controller)
ssh -o BatchMode=yes "$host" "mkdir -p $remote && chmod 755 $remote"
scp -q "$tmp/controller.test" "$host:$remote/controller.test"

ssh -o BatchMode=yes "$host" "sudo tee /etc/systemd/system/$unit >/dev/null" <<UNIT
[Unit]
Description=Junction 测试用内核替身（可随时删除）

[Service]
RuntimeDirectory=junction-test
ExecStart=/bin/sh -c 'trap "echo reload >> /run/junction-test/reloads" HUP; while :; do sleep 1 & wait \$!; done'
ExecReload=/bin/kill -HUP \$MAINPID
UNIT
ssh -o BatchMode=yes "$host" "sudo systemctl daemon-reload && sudo systemctl start $unit"

env_common="JUNCTION_TEST_UNIT=$unit JUNCTION_TEST_RELOAD_FILE=/run/junction-test/reloads"
echo "== root"
ssh -o BatchMode=yes "$host" "sudo env $env_common $remote/controller.test -test.v -test.run Systemd"
echo "== 无权限用户（nobody）"
ssh -o BatchMode=yes "$host" "sudo -u nobody env $env_common JUNCTION_TEST_EXPECT_DENIED=1 $remote/controller.test -test.v -test.run Systemd"
