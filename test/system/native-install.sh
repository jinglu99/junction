#!/usr/bin/env bash
# 在测试机上验证 native 安装 / 升级 / 卸载与权限边界（docs/development/testing.md「端到端测试」、docs/design/acceptance.md）。
# 测试机由 JUNCTION_TEST_HOST（user@host，SSH 密钥 + 免密 sudo）指定，可写在仓库根目录 .env。
# 会在测试机上安装 Junction、改 ip_forward 和 systemd-resolved，结束时用 uninstall.sh --purge 恢复。
set -euo pipefail

root="$(cd "$(dirname "$0")/../.." && pwd)"
[ -f "$root/.env" ] && { set -a; . "$root/.env"; set +a; }
host="${JUNCTION_TEST_HOST:?未设置 JUNCTION_TEST_HOST}"
ssh_() { ssh -o BatchMode=yes "$host" "$@"; }

case "$(ssh_ uname -m)" in
  x86_64) arch=amd64 ;; aarch64) arch=arm64 ;; armv7l) arch=armv7 ;;
  *) echo "不支持的架构" >&2; exit 1 ;;
esac
tmp="$(mktemp -d)"
remote=/tmp/junction-install-test
cleanup() {
  ssh_ "sudo $remote/pkg/native/uninstall.sh --purge >/dev/null 2>&1; rm -rf $remote" || true
  rm -rf "$tmp"
}
trap cleanup EXIT

pass=0
ok() { echo "  ✓ $*"; pass=$((pass + 1)); }
fail() { echo "  ✗ $*" >&2; exit 1; }
check() { local desc="$1"; shift; if ssh_ "$@" >/dev/null 2>&1; then ok "$desc"; else fail "$desc"; fi; }
check_not() { local desc="$1"; shift; if ssh_ "$@" >/dev/null 2>&1; then fail "$desc"; else ok "$desc"; fi; }

echo "== 打包 linux/$arch"
(cd "$root" && make web >/dev/null && scripts/package.sh "$arch" v0.0.0-systest "$tmp" >/dev/null)
pkg="$(ls "$tmp"/*.tar.gz)"
ssh_ "rm -rf $remote && mkdir -p $remote/pkg"
scp -q "$pkg" "$host:$remote/pkg.tar.gz"
ssh_ "tar -xzf $remote/pkg.tar.gz -C $remote/pkg --strip-components=1"

orig_fwd="$(ssh_ sysctl -n net.ipv4.ip_forward)"
orig_resolv="$(ssh_ readlink /etc/resolv.conf || echo file)"
lan_ip="$(ssh_ "ip -4 route get 1.1.1.1 | sed -n 's/.* src \([0-9.]*\).*/\1/p'")"
api="http://$lan_ip:8080"
login() { ssh_ "curl -sf -c /tmp/jc -H 'Content-Type: application/json' -d '{\"password\":\"systest-pw\"}' $api/api/login && curl -sf -b /tmp/jc $api/api/state"; }

echo "== 安装（polkit）"
ssh_ "sudo JUNCTION_ADMIN_PASSWORD=systest-pw $remote/pkg/native/install.sh --package $remote/pkg.tar.gz --lan-ip $lan_ip --auth polkit"
check "三个服务都在运行" "systemctl is-active junction-init junction-kernel junction"
check "内核以 root 运行，管理服务以 junction 运行" "test \"\$(ps -o user= -p \$(systemctl show -p MainPID --value junction-kernel))\" = root && test \"\$(ps -o user= -p \$(systemctl show -p MainPID --value junction))\" = junction"
check "数据目录属主 junction、权限 700；数据库 600" "sudo stat -c '%U %a' /var/lib/junction | grep -qx 'junction 700' && sudo stat -c %a /var/lib/junction/junction.db | grep -qx 600"
check "环境变量文件 640 root:junction" "sudo stat -c '%U:%G %a' /etc/junction/junction.env | grep -qx 'root:junction 640'"
check "ip_forward=1，resolved 不再占用 53" "test \$(sysctl -n net.ipv4.ip_forward) = 1 && ! ss -lntu | grep -q '127.0.0.53%lo:53'"
check "本机 DNS 仍可用" "getent hosts github.com"
check "内核 API 只监听 127.0.0.1:9090" "ss -lnt | grep -q '127.0.0.1:9090'"
state="$(login)" || fail "登录管理页面"
echo "$state" | grep -q '"appliedRevisionId":1' && ok "登录后看到版本 #1" || fail "state = $state"
check "内核版本可读" "curl -sf -b /tmp/jc $api/api/kernel | grep -q '\"running\":true'"
check "经白名单反代读内核" "curl -sf -b /tmp/jc $api/kernel/version"
check "管理页面可访问" "curl -sf $api/ | grep -q '<div id=\"app\">'"
check "junction 可以重载内核（polkit）" "sudo -u junction systemctl reload junction-kernel.service"
check "junction 可以重启内核（polkit）" "sudo -u junction systemctl restart junction-kernel.service && sleep 2 && systemctl is-active junction-kernel"
check_not "junction 不能操作其他服务" "sudo -u junction systemctl restart cron.service"
check_not "junction 不能停掉管理服务以外的 unit（ssh）" "sudo -u junction systemctl stop ssh.service"
check_not "junction 不能写内核目录" "sudo -u junction touch /usr/local/lib/junction/kernels/mihomo/current/x"

echo "== 管理服务宕机不影响内核"
kpid="$(ssh_ systemctl show -p MainPID --value junction-kernel)"
ssh_ "sudo systemctl kill -s KILL junction.service; sleep 4"
check "管理服务被拉起" "systemctl is-active junction"
check "内核 PID 未变" "test \$(systemctl show -p MainPID --value junction-kernel) = $kpid"

echo "== 应用一次修改后升级"
login >/dev/null || fail "管理服务重启后重新登录"
ver="$(ssh_ "curl -s -b /tmp/jc $api/api/working" | sed -n 's/.*"version":\([0-9]*\)}$/\1/p')"
[ -n "$ver" ] || fail "读取工作副本版本"
out="$(ssh_ "curl -s -w ' HTTP%{http_code}' -b /tmp/jc -X PUT -H 'If-Match: $ver' -H 'Content-Type: application/json' -d '[{\"id\":\"r1\",\"order\":1,\"type\":\"DOMAIN-SUFFIX\",\"value\":\"example.com\",\"target\":\"DIRECT\",\"noResolve\":false,\"enabled\":true,\"note\":\"\"},{\"id\":\"rule_match\",\"order\":2,\"type\":\"MATCH\",\"value\":\"\",\"target\":\"DIRECT\",\"noResolve\":false,\"enabled\":true,\"note\":\"\"}]' $api/api/rules")"
echo "$out" | grep -q 'HTTP200' && ok "保存规则" || fail "保存规则：$out"
out="$(ssh_ "curl -s -b /tmp/jc -X POST $api/api/apply")"
echo "$out" | grep -q '"ok":true' && ok "应用成功（版本 #2）" || fail "应用失败：$out"
kpid="$(ssh_ systemctl show -p MainPID --value junction-kernel)"
ssh_ "sudo $remote/pkg/native/install.sh --package $remote/pkg.tar.gz" | tail -1
check "升级后服务正常" "systemctl is-active junction-kernel junction"
check "升级不重启内核" "test \$(systemctl show -p MainPID --value junction-kernel) = $kpid"
state="$(login)" || fail "升级后登录"
echo "$state" | grep -q '"appliedRevisionId":2' && ok "升级后数据保留（版本 #2）" || fail "state = $state"

echo "== 订阅：预检 → 应用写缓存 → 内核（root）重新拉取 → 换地址后管理服务覆盖缓存"
ssh_ "mkdir -p /tmp/jsub && cd /tmp/jsub && printf 'proxies:\n  - {name: n1, type: socks5, server: 127.0.0.1, port: 1}\n' > a.yaml && printf 'proxies:\n  - {name: n1, type: socks5, server: 127.0.0.1, port: 1}\n  - {name: n2, type: socks5, server: 127.0.0.1, port: 2}\n' > b.yaml && (nohup python3 -m http.server 18080 --bind 127.0.0.1 >/dev/null 2>&1 &) && sleep 1"
jcurl() { ssh_ "curl -s -b /tmp/jc -c /tmp/jc -H 'Content-Type: application/json' $*"; }
wver() { jcurl "$api/api/working" | sed -n 's/.*"version":\([0-9]*\)}$/\1/p'; }
jcurl "-d '{\"url\":\"http://127.0.0.1:18080/a.yaml\"}' $api/api/subscriptions/test" | grep -q '"ok":true' && ok "预检通过" || fail "预检"
sid="$(jcurl "-X POST -H 'If-Match: $(wver)' -d '{\"name\":\"本机订阅\",\"url\":\"http://127.0.0.1:18080/a.yaml\",\"interval\":3600,\"enabled\":true}' $api/api/subscriptions" | sed -n 's/.*"id":"\([^"]*\)".*/\1/p')"
[ -n "$sid" ] && ok "保存订阅 $sid" || fail "保存订阅"
jcurl "-X POST -H 'If-Match: $(wver)' -d '{\"name\":\"代理\",\"type\":\"select\",\"members\":[],\"providers\":[\"$sid\"]}' $api/api/groups" | grep -q version || fail "新建分组"
out="$(jcurl "-X POST $api/api/apply")"; echo "$out" | grep -q '1 个节点，与预检一致' && ok "应用后节点数一致" || fail "应用：$out"
check "缓存文件在管理服务预建的目录里" "sudo stat -c '%U' /var/lib/junction/mihomo/providers/proxy | grep -qx junction && sudo test -f /var/lib/junction/mihomo/providers/proxy/$sid.yaml"
jcurl "-X POST $api/api/subscriptions/$sid/refresh" | grep -q '"ok":true' && ok "内核（root）重新拉取并写缓存" || fail "立即更新"
jcurl "-d '{\"url\":\"http://127.0.0.1:18080/b.yaml\"}' $api/api/subscriptions/test" | grep -q '"ok":true' || fail "预检新地址"
jcurl "-X PUT -H 'If-Match: $(wver)' -d '{\"name\":\"本机订阅\",\"url\":\"http://127.0.0.1:18080/b.yaml\",\"interval\":3600,\"enabled\":true}' $api/api/subscriptions/$sid" | grep -q version || fail "换地址"
out="$(jcurl "-X POST $api/api/apply")"; echo "$out" | grep -q '2 个节点，与预检一致' && ok "换地址后管理服务覆盖了缓存，内核拿到 2 个节点" || fail "换地址应用：$out"
ssh_ "pkill -f 'http.serve[r] 18080'; rm -rf /tmp/jsub"

echo "== 卸载（保留数据）"
ssh_ "sudo $remote/pkg/native/uninstall.sh" | tail -1
check_not "服务已删除" "systemctl cat junction.service"
check "数据保留" "sudo test -f /var/lib/junction/junction.db"
check "ip_forward 恢复为 $orig_fwd" "test \$(sysctl -n net.ipv4.ip_forward) = $orig_fwd"
check "resolv.conf 恢复" "test \"\$(readlink /etc/resolv.conf || echo file)\" = '$orig_resolv'"
check "resolved 重新监听 53" "sleep 1; ss -lnu | grep -q '127.0.0.53%lo:53'"
check "本机 DNS 可用" "getent hosts github.com"

echo "== 重新安装（sudoers 退路）继续使用原数据"
ssh_ "sudo $remote/pkg/native/install.sh --package $remote/pkg.tar.gz --lan-ip $lan_ip --auth sudoers" | tail -1
state="$(login)" || fail "重装后登录"
echo "$state" | grep -q '"appliedRevisionId":4' && ok "重装后继续使用原数据（版本 #4）" || fail "state = $state"
check "没有安装 polkit 规则" "test ! -e /etc/polkit-1/rules.d/50-junction.rules"
check "junction 经 sudo 可以重载内核" "sudo -u junction sudo -n /usr/bin/systemctl reload junction-kernel.service"
check_not "junction 经 sudo 不能操作其他服务" "sudo -u junction sudo -n /usr/bin/systemctl restart cron.service"

echo "== 彻底卸载"
ssh_ "sudo $remote/pkg/native/uninstall.sh --purge" | tail -1
check "数据、配置、用户都已删除" "test ! -e /var/lib/junction && test ! -e /etc/junction && ! id junction"
echo "全部通过：$pass 项"
