#!/usr/bin/env bash
# 在测试机上验证内核更新服务（docs/design/kernels.md「内核在线更新」、docs/development/build-deploy.md「native 模式」）：服务用户 junction 经 polkit / sudoers
# 启动 junction-kernel-update@<实例>.service，更新服务以 root 下载一个真实的 mihomo 版本、校验 sha256、
# 安装并切换 current，以及权限边界（docs/design/acceptance.md「内核在线更新」「更新权限边界」）。
# 测试机由 JUNCTION_TEST_HOST（user@host，SSH 密钥 + 免密 sudo）指定，可写在仓库根目录 .env。
# 发布信息和发布文件由测试机上的一个“GitHub 替身”提供（文件在本机从官方 GitHub 下载并核对 sha256，
# 见 deploy/kernels.lock 的 MIHOMO_PREVIOUS_*），测试机连不连得上 GitHub 都能跑；连得上时最后再从真的 GitHub 装一次。
# 会在测试机上安装 Junction、改 ip_forward 和 systemd-resolved，结束时用 uninstall.sh --purge 恢复。
set -euo pipefail

root="$(cd "$(dirname "$0")/../.." && pwd)"
[ -f "$root/.env" ] && { set -a; . "$root/.env"; set +a; }
host="${JUNCTION_TEST_HOST:?未设置 JUNCTION_TEST_HOST}"
# 额外安装的 mihomo 版本：发行包自带版本的上一个修订版，锁文件里记着各平台的 sha256
. "$root/deploy/kernels.lock"
other="${MIHOMO_PREVIOUS_VERSION:?deploy/kernels.lock 里没有 MIHOMO_PREVIOUS_VERSION}"
[ "$other" != "$MIHOMO_VERSION" ] || { echo "MIHOMO_PREVIOUS_VERSION 不能和自带的版本相同" >&2; exit 1; }
ssh_() { ssh -o BatchMode=yes "$host" "$@"; }

case "$(ssh_ uname -m)" in
  x86_64) arch=amd64; plat=linux-amd64-compatible ;; aarch64) arch=arm64; plat=linux-arm64 ;; armv7l) arch=armv7; plat=linux-armv7 ;;
  *) echo "不支持的架构" >&2; exit 1 ;;
esac
asset="mihomo-$plat-$other.gz"
want_sha="MIHOMO_PREVIOUS_SHA256_$arch"
want_sha="${!want_sha:?deploy/kernels.lock 里没有 MIHOMO_PREVIOUS_SHA256_$arch}"

sha256() { if command -v sha256sum >/dev/null; then sha256sum "$1" | cut -d' ' -f1; else shasum -a 256 "$1" | cut -d' ' -f1; fi; }

tmp="$(mktemp -d)"
remote=/tmp/junction-update-test
standin=18090 # 测试机上“GitHub 替身”的端口，只监听 127.0.0.1
cleanup() {
  ssh_ "sudo $remote/pkg/native/uninstall.sh --purge >/dev/null 2>&1; pkill -f 'http.serve[r] $standin' 2>/dev/null; rm -rf $remote /tmp/jc" || true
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
echo "== 下载 $asset 并核对 sha256"
curl -fsSL --retry 3 -m 600 -o "$tmp/$asset" "https://github.com/MetaCubeX/mihomo/releases/download/$other/$asset"
got="$(sha256 "$tmp/$asset")"
[ "$got" = "$want_sha" ] || { echo "$asset 的 sha256 不对：$got，期望 $want_sha" >&2; exit 1; }
ssh_ "rm -rf $remote && mkdir -p $remote/pkg $remote/gh/repos/MetaCubeX/mihomo/releases/tags $remote/gh/MetaCubeX/mihomo/releases/download/$other"
scp -q "$tmp"/*.tar.gz "$host:$remote/pkg.tar.gz"
scp -q "$tmp/$asset" "$host:$remote/gh/MetaCubeX/mihomo/releases/download/$other/$asset"
ssh_ "tar -xzf $remote/pkg.tar.gz -C $remote/pkg --strip-components=1"
# “GitHub 替身”：按 GitHub 的路径给出发布信息（含文件的 sha256）和发布文件
ssh_ "printf '{\"tag_name\":\"$other\",\"prerelease\":false,\"published_at\":\"2026-10-21T16:56:13Z\",\"body\":\"\",\"assets\":[{\"name\":\"$asset\",\"size\":$(stat -f %z "$tmp/$asset"),\"digest\":\"sha256:$want_sha\"}]}' > $remote/gh/repos/MetaCubeX/mihomo/releases/tags/$other"
ssh_ "cd $remote/gh && (nohup python3 -m http.server $standin --bind 127.0.0.1 >/dev/null 2>&1 &) && sleep 1"
check "GitHub 替身提供了发布信息" "curl -sf http://127.0.0.1:$standin/repos/MetaCubeX/mihomo/releases/tags/$other | grep -q '\"digest\":\"sha256:$want_sha\"'"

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
# 数据目录只有 junction 用户能进，要用 root 看
check "两个内核的数据目录都建好了（更新服务的单元把它们列为可写路径）" "sudo test -d /var/lib/junction/mihomo && sudo test -d /var/lib/junction/singbox"
# 更新服务只能写内核目录、内核的数据子目录和报告目录，其余位置（包括管理服务的数据库）只读
rw_paths="$(ssh_ "systemctl show -p ReadWritePaths 'junction-kernel-update@x.service'")"
rw="$(printf '%s\n' "$rw_paths" | sed 's/^ReadWritePaths=//' | tr -s ' \n' '\n\n' | grep '^/' | sort | tr '\n' ' ')"
check "更新服务的其余位置只读（ProtectSystem=strict）" "systemctl show -p ProtectSystem 'junction-kernel-update@x.service' | grep -qx 'ProtectSystem=strict'"
[ "$rw" = "$kernels /var/lib/junction/mihomo /var/lib/junction/singbox " ] || fail "更新服务的可写范围不对：$rw"
ok "更新服务的可写范围只有内核目录、内核数据子目录（$rw）"
# 让更新服务从“GitHub 替身”取发布信息和文件
ssh_ "sudo sed -i '/^RELEASE_/d' /etc/junction/junction.env && printf 'RELEASE_API_BASE=http://127.0.0.1:$standin\\nRELEASE_DOWNLOAD_BASE=http://127.0.0.1:$standin\\n' | sudo tee -a /etc/junction/junction.env >/dev/null"
kpid="$(ssh_ systemctl show -p MainPID --value junction-kernel)"

echo "== junction 用户经 polkit 启动更新服务：下载、校验、安装 $other"
ssh_ "sudo -u junction systemctl start '$unit'" || fail "更新服务启动失败：$(ssh_ "journalctl -u '$unit' --no-pager -n 20" 2>&1 | tail -8)"
check "current 指向新版本" "test \"\$(readlink $kernels/mihomo/current)\" = $other"
check "新版本的二进制属于 root、能运行，报的版本号对" "test \"\$(stat -c %U $kernels/mihomo/$other/mihomo)\" = root && \"$kernels/mihomo/$other/mihomo\" -v | grep -q \"$other\""
check "报告写着成功" "grep -q '\"ok\":true' $reports/$instance.json"
check "报告属于 root、管理服务读得到" "test \"\$(stat -c %U $reports/$instance.json)\" = root && sudo -u junction cat $reports/$instance.json"
check "更新期间内核没有重启" "test \"\$(systemctl show -p MainPID --value junction-kernel)\" = $kpid"
check "自带的版本还保留着" "test -x $kernels/mihomo/$MIHOMO_VERSION/mihomo"
check "管理服务能读、能执行新版本的二进制" "sudo -u junction \"$kernels/mihomo/$other/mihomo\" -v"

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
check_not "junction 经 sudo 不能停掉更新服务以外的单元" "sudo -u junction sudo -n /usr/bin/systemctl stop 'junction-kernel-update@x.service'"

if ssh_ "curl -sf -m 15 -o /dev/null https://api.github.com/repos/MetaCubeX/mihomo/releases/tags/$other"; then
  echo "== 从真的 GitHub 再装一次（删掉刚装的版本，让它重新下载）"
  ssh_ "sudo rm -rf $kernels/mihomo/$other && sudo sed -i '/^RELEASE_/d' /etc/junction/junction.env"
  ssh_ "sudo -u junction sudo -n /usr/bin/systemctl start '$unit'" || fail "从真的 GitHub 更新失败：$(ssh_ "journalctl -u '$unit' --no-pager -n 10" 2>&1 | tail -6)"
  check "从真的 GitHub 下载并安装成功" "test \"\$(readlink $kernels/mihomo/current)\" = $other && \"$kernels/mihomo/$other/mihomo\" -v | grep -q \"$other\""
else
  echo "== 测试机连不上 GitHub 的接口：跳过从真的 GitHub 安装"
fi

echo "== 卸载"
ssh_ "sudo $remote/pkg/native/uninstall.sh --purge" | tail -1
check "程序、内核、数据、报告目录都已删除" "test ! -e /usr/local/lib/junction && test ! -e /var/lib/junction && test ! -e /run/junction && test ! -e /etc/systemd/system/junction-kernel-update@.service"
check "ip_forward 恢复为 $orig_fwd" "test \$(sysctl -n net.ipv4.ip_forward) = $orig_fwd"
check "resolv.conf 恢复" "test \"\$(readlink /etc/resolv.conf || echo file)\" = '$orig_resolv'"
echo "全部通过：$pass 项"
