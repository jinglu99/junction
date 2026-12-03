#!/usr/bin/env bash
# 在测试机上验证内核更新服务（设计文档 11.4 节、开发文档 8.3 节）：服务用户 junction 经 polkit / sudoers
# 启动 junction-kernel-update@<实例>.service，更新服务以 root 下载一个真实的 mihomo 版本、校验 sha256、
# 安装并切换 current，以及权限边界（设计文档第 19 节“内核在线更新”“更新权限边界”）。
# 测试机由 JUNCTION_TEST_HOST（user@host，SSH 密钥 + 免密 sudo）指定，可写在仓库根目录 .env；
# 测试机要能访问 GitHub。会在测试机上安装 Junction、改 ip_forward 和 systemd-resolved，结束时用 uninstall.sh --purge 恢复。
set -euo pipefail

root="$(cd "$(dirname "$0")/../.." && pwd)"
[ -f "$root/.env" ] && { set -a; . "$root/.env"; set +a; }
host="${JUNCTION_TEST_HOST:?未设置 JUNCTION_TEST_HOST}"
# 要额外安装的 mihomo 版本（官方发布过、和发行包自带的不同）；默认取自带版本的上一个修订版
. "$root/deploy/kernels.lock"
other="${JUNCTION_TEST_KERNEL_VERSION:-}"
if [ -z "$other" ]; then
  other="v${MIHOMO_VERSION#v}"
  major="${other#v}"; major="${major%%.*}"
  rest="${other#*.}"; minor="${rest%%.*}"; patch="${rest#*.}"
  [ "$patch" != 0 ] || { echo "自带的内核版本是 $MIHOMO_VERSION，修订号是 0：请用 JUNCTION_TEST_KERNEL_VERSION 指定另一个版本" >&2; exit 1; }
  other="v$major.$minor.$((patch - 1))"
fi
[ "$other" != "$MIHOMO_VERSION" ] || { echo "JUNCTION_TEST_KERNEL_VERSION 不能和自带的版本相同" >&2; exit 1; }
ssh_() { ssh -o BatchMode=yes "$host" "$@"; }

case "$(ssh_ uname -m)" in
  x86_64) arch=amd64 ;; aarch64) arch=arm64 ;; armv7l) arch=armv7 ;;
  *) echo "不支持的架构" >&2; exit 1 ;;
esac
tmp="$(mktemp -d)"
remote=/tmp/junction-update-test
cleanup() {
  ssh_ "sudo $remote/pkg/native/uninstall.sh --purge >/dev/null 2>&1; rm -rf $remote /tmp/jc" || true
  rm -rf "$tmp"
}
trap cleanup EXIT

pass=0
ok() { echo "  ✓ $*"; pass=$((pass + 1)); }
fail() { echo "  ✗ $*" >&2; exit 1; }
check() { local desc="$1"; shift; if ssh_ "$@" >/dev/null 2>&1; then ok "$desc"; else fail "$desc"; fi; }
check_not() { local desc="$1"; shift; if ssh_ "$@" >/dev/null 2>&1; then fail "$desc"; else ok "$desc"; fi; }

echo "== 打包 linux/$arch（自带的内核 $MIHOMO_VERSION，额外安装 $other）"
(cd "$root" && make web >/dev/null && scripts/package.sh "$arch" v0.0.0-systest "$tmp" >/dev/null)
ssh_ "rm -rf $remote && mkdir -p $remote/pkg"
scp -q "$tmp"/*.tar.gz "$host:$remote/pkg.tar.gz"
ssh_ "tar -xzf $remote/pkg.tar.gz -C $remote/pkg --strip-components=1"

orig_fwd="$(ssh_ sysctl -n net.ipv4.ip_forward)"
orig_resolv="$(ssh_ readlink /etc/resolv.conf || echo file)"
lan_ip="$(ssh_ "ip -4 route get 1.1.1.1 | sed -n 's/.* src \([0-9.]*\).*/\1/p'")"
api="http://$lan_ip:8080"
login() { ssh_ "curl -sf -c /tmp/jc -H 'Content-Type: application/json' -d '{\"password\":\"systest-pw\"}' $api/api/login && curl -sf -b /tmp/jc $api/api/state"; }
kernels=/usr/local/lib/junction/kernels
reports=/run/junction/update
instance="mihomo-$other-direct"
unit="junction-kernel-update@$instance.service"

echo "== 安装（polkit）"
ssh_ "sudo JUNCTION_ADMIN_PASSWORD=systest-pw $remote/pkg/native/install.sh --package $remote/pkg.tar.gz --lan-ip $lan_ip --auth polkit"
check "三个服务都在运行" "systemctl is-active junction-init junction-kernel junction"
check "更新服务的模板 unit 已安装" "systemctl cat 'junction-kernel-update@.service'"
check "自带的内核是当前版本" "test \"\$(readlink $kernels/mihomo/current)\" = $MIHOMO_VERSION"
# 更新服务只能写内核目录、内核的数据子目录和报告目录，其余位置（包括管理服务的数据库）只读
check "更新服务的可写范围只有内核目录、内核数据子目录和报告目录" "systemctl show -p ProtectSystem 'junction-kernel-update@x.service' | grep -qx 'ProtectSystem=strict' && systemctl show -p ReadWritePaths 'junction-kernel-update@x.service' | tr ' ' '\n' | sort | tr '\n' ' ' | grep -qx '$kernels /var/lib/junction/mihomo /var/lib/junction/singbox '"
kpid="$(ssh_ systemctl show -p MainPID --value junction-kernel)"

echo "== junction 用户经 polkit 启动更新服务：从 GitHub 下载、校验、安装 $other"
ssh_ "sudo -u junction systemctl start '$unit'" || fail "更新服务启动失败：$(ssh_ "journalctl -u '$unit' --no-pager -n 20" 2>&1 | tail -8)"
check "current 指向新版本" "test \"\$(readlink $kernels/mihomo/current)\" = $other"
check "新版本的二进制属于 root、能运行，报的版本号对" "test \"\$(stat -c %U $kernels/mihomo/$other/mihomo)\" = root && \"$kernels/mihomo/$other/mihomo\" -v | grep -q \"$other\""
check "更新服务用新版本校验过当前配置（数据目录只读时也能校验）" "journalctl -u '$unit' --no-pager | grep -q '已安装并切换为当前版本'"
check "报告写着成功" "grep -q '\"ok\":true' $reports/$instance.json"
check "报告属于 root、管理服务读得到" "test \"\$(stat -c %U $reports/$instance.json)\" = root && sudo -u junction cat $reports/$instance.json"
check "更新期间内核没有重启" "test \"\$(systemctl show -p MainPID --value junction-kernel)\" = $kpid"
check "自带的版本还保留着" "test -x $kernels/mihomo/$MIHOMO_VERSION/mihomo"

echo "== 重启内核后经 current 用上新版本"
ssh_ "sudo -u junction systemctl restart junction-kernel.service"
sleep 3
login >/dev/null || fail "登录"
check "内核在运行，报的是新版本" "curl -sf -b /tmp/jc $api/api/kernel | grep -q '\"running\":true' && curl -sf -b /tmp/jc $api/api/kernel | grep -q '\"version\":\"$other\"'"

echo "== 切回自带的版本（已经安装过，不用再下载）"
ssh_ "sudo -u junction systemctl start 'junction-kernel-update@mihomo-$MIHOMO_VERSION-direct.service'"
check "current 指回自带的版本" "test \"\$(readlink $kernels/mihomo/current)\" = $MIHOMO_VERSION"
ssh_ "sudo -u junction systemctl restart junction-kernel.service"
sleep 3
login >/dev/null || fail "登录"
check "重启后内核报的是自带的版本" "curl -sf -b /tmp/jc $api/api/kernel | grep -q '\"version\":\"$MIHOMO_VERSION\"'"

echo "== 权限边界"
check_not "junction 不能写内核目录" "sudo -u junction touch $kernels/mihomo/$other/x"
check_not "junction 不能改 current 链接" "sudo -u junction ln -sfn $other $kernels/mihomo/current.tmp"
check_not "junction 不能写报告目录" "sudo -u junction touch $reports/forged.json"
check_not "实例名不合法的更新服务不会成功" "sudo -u junction systemctl start 'junction-kernel-update@mihomo-..-direct.service'"
check "不合法的实例没有改动任何东西" "test \"\$(readlink $kernels/mihomo/current)\" = $MIHOMO_VERSION && test ! -e $reports/mihomo-..-direct.json"
check_not "junction 不能借更新服务的模板名启动别的服务" "sudo -u junction systemctl start 'junction-kernel-update@x.service cron.service'"
check_not "junction 不能操作其他服务" "sudo -u junction systemctl restart cron.service"

echo "== sudoers 退路"
ssh_ "sudo $remote/pkg/native/install.sh --package $remote/pkg.tar.gz --auth sudoers" | tail -1
check "没有安装 polkit 规则" "test ! -e /etc/polkit-1/rules.d/50-junction.rules"
ssh_ "sudo -u junction sudo -n /usr/bin/systemctl start '$unit'" || fail "经 sudo 启动更新服务失败"
check "junction 经 sudo 能启动更新服务" "test \"\$(readlink $kernels/mihomo/current)\" = $other"
check_not "junction 经 sudo 不能操作其他服务" "sudo -u junction sudo -n /usr/bin/systemctl restart cron.service"
check_not "junction 经 sudo 不能改更新服务的参数形式" "sudo -u junction sudo -n /usr/bin/systemctl stop 'junction-kernel-update@x.service'"

echo "== 卸载"
ssh_ "sudo $remote/pkg/native/uninstall.sh --purge" | tail -1
check "程序、内核、数据、报告目录都已删除" "test ! -e /usr/local/lib/junction && test ! -e /var/lib/junction && test ! -e /run/junction && test ! -e /etc/systemd/system/junction-kernel-update@.service"
check "ip_forward 恢复为 $orig_fwd" "test \$(sysctl -n net.ipv4.ip_forward) = $orig_fwd"
check "resolv.conf 恢复" "test \"\$(readlink /etc/resolv.conf || echo file)\" = '$orig_resolv'"
echo "全部通过：$pass 项"
