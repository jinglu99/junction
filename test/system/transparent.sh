#!/usr/bin/env bash
# 系统级端到端：native 旁路由 + TUN（docs/design/acceptance.md 中 M1 相关项，T2 / T3）。
# 测试机由 JUNCTION_TEST_HOST 指定（SSH 密钥 + 免密 sudo）。会在测试机上安装 Junction、开 TUN 改路由，
# 并建网络命名空间 jdev 模拟“网关指向小主机的局域网设备”；结束时全部清理（uninstall.sh --purge）。
# 需要测试机能访问外网（1.1.1.1、www.baidu.com、mirrors.aliyun.com）。
set -euo pipefail

root="$(cd "$(dirname "$0")/../.." && pwd)"
[ -f "$root/.env" ] && { set -a; . "$root/.env"; set +a; }
host="${JUNCTION_TEST_HOST:?未设置 JUNCTION_TEST_HOST}"
ssh_() { ssh -o BatchMode=yes -o ConnectTimeout=10 "$host" "$@"; }

case "$(ssh_ uname -m)" in
  x86_64) arch=amd64 ;; aarch64) arch=arm64 ;; armv7l) arch=armv7 ;;
  *) echo "不支持的架构" >&2; exit 1 ;;
esac
tmp="$(mktemp -d)"
remote=/tmp/junction-tun-test
cleanup() {
  # KEEP=1 时失败后保留现场排查（保险定时器会在 15 分钟后停掉内核）
  if [ "${KEEP:-}" = 1 ] && [ "${done:-}" != 1 ]; then echo "保留现场：$host"; rm -rf "$tmp"; return; fi
  ssh_ "sudo iptables -D FORWARD -i jveth0 -j ACCEPT 2>/dev/null; sudo iptables -D FORWARD -o jveth0 -j ACCEPT 2>/dev/null; sudo systemctl stop junction-systest-guard.timer 2>/dev/null; sudo ip netns del jdev 2>/dev/null; sudo ip link del jveth0 2>/dev/null; sudo rm -rf /etc/netns/jdev; sudo $remote/pkg/native/uninstall.sh --purge >/dev/null 2>&1; rm -rf $remote" || true
  rm -rf "$tmp"
}
trap cleanup EXIT

pass=0
ok() { echo "  ✓ $*"; pass=$((pass + 1)); }
fail() { echo "  ✗ $*" >&2; exit 1; }
check() { local d="$1"; shift; if ssh_ "$@" >/dev/null 2>&1; then ok "$d"; else fail "$d"; fi; }
check_not() { local d="$1"; shift; if ssh_ "$@" >/dev/null 2>&1; then fail "$d"; else ok "$d"; fi; }

echo "== 打包并安装"
(cd "$root" && make web >/dev/null && scripts/package.sh "$arch" v0.0.0-systest "$tmp" >/dev/null)
ssh_ "rm -rf $remote && mkdir -p $remote/pkg"
scp -q "$tmp"/*.tar.gz "$host:$remote/pkg.tar.gz"
ssh_ "tar -xzf $remote/pkg.tar.gz -C $remote/pkg --strip-components=1"
lan_ip="$(ssh_ "ip -4 route get 1.1.1.1 | sed -n 's/.* src \([0-9.]*\).*/\1/p'")"
api="http://$lan_ip:8080"
ssh_ "sudo JUNCTION_ADMIN_PASSWORD=systest-pw $remote/pkg/native/install.sh --package $remote/pkg.tar.gz --lan-ip $lan_ip" | tail -1
check "开 TUN 之前本机能直连 1.1.1.1" "curl -s -m 5 -o /dev/null http://1.1.1.1"

# 保险：15 分钟后无论如何停掉内核，避免 TUN 出问题时测试机失联
ssh_ "sudo systemd-run --quiet --unit junction-systest-guard --on-active=15min /usr/bin/systemctl stop junction-kernel.service"

api_call() { # $1=方法 $2=路径 [$3=body] [$4=If-Match]
  ssh_ "curl -s -b /tmp/jc -c /tmp/jc -X $1 ${4:+-H 'If-Match: $4'} -H 'Content-Type: application/json' ${3:+-d '$3'} $api$2"
}
version() { api_call GET /api/working | sed -n 's/.*"version":\([0-9]*\)}$/\1/p'; }
apply() { api_call POST /api/apply '{"message":"'"$1"'"}' | grep -q '"ok":true'; }
api_call POST /api/login '{"password":"systest-pw"}' >/dev/null

echo "== 开启 TUN（auto-route + auto-redirect + DNS 劫持），规则：1.1.1.1 拒绝，其余直连"
base='{"mixedPort":7890,"allowLan":true,"logLevel":"info","ipv6":false,"sniff":false,
"dns":{"listen":"0.0.0.0:53","mode":"fake-ip","fakeIpRange":"198.18.0.1/16","fakeIpFilter":["+.lan","+.local"],"preventLeak":false,
"nameservers":["https://dns.alidns.com/dns-query"],"domestic":{"ruleSets":[],"nameservers":[],"realIp":false},"bootstrapNameservers":["223.5.5.5"]},
"tun":{"enable":true,"stack":"system","autoRoute":true,"autoRedirect":true,"dnsHijack":["any:53","tcp://any:53"],"excludeUid":[]}}'
base="$(echo "$base" | tr -d '\n')"
out="$(api_call PUT /api/base-settings "$base" "$(version)")"; echo "$out" | grep -q version || fail "保存通用设置：$out"
rules() { echo '[{"id":"r-block","order":1,"type":"IP-CIDR","value":"1.1.1.1/32","target":"REJECT","noResolve":true,"enabled":true,"note":""},{"id":"r-var","order":2,"type":"IP-CIDR","value":"'"$1"'","target":"DIRECT","noResolve":true,"enabled":true,"note":""},{"id":"rule_match","order":3,"type":"MATCH","value":"","target":"DIRECT","noResolve":false,"enabled":true,"note":""}]'; }
out="$(api_call PUT /api/rules "$(rules 10.250.0.0/16)" "$(version)")"; echo "$out" | grep -q version || fail "保存规则：$out"
apply "开启 TUN" && ok "应用成功（开启 TUN）" || fail "应用失败"
sleep 3
check "SSH 仍然可用、TUN 网卡已建立" "ip -o link show | grep -q -i 'meta\|utun\|tun'"
tun="$(ssh_ "ip -o link show | grep -io 'Meta[^:]*' | head -1")"
[ -n "$tun" ] || tun=Meta
idx_before="$(ssh_ cat /sys/class/net/$tun/ifindex)"

echo "== T3：exclude-uid（管理服务用户绕开 TUN）"
check_not "root 访问 1.1.1.1 走 TUN 被规则拒绝" "curl -s -m 5 -o /dev/null http://1.1.1.1"
check_not "nobody 访问 1.1.1.1 同样被拒绝" "sudo -u nobody curl -s -m 5 -o /dev/null http://1.1.1.1"
check "junction 用户访问 1.1.1.1 直连成功（被 exclude-uid 排除）" "sudo -u junction curl -s -m 5 -o /dev/null http://1.1.1.1"

echo "== 局域网设备（网络命名空间 jdev，网关和 DNS 指向小主机）"
ssh_ "sudo ip netns add jdev && sudo ip link add jveth0 type veth peer name jveth1 && sudo ip link set jveth1 netns jdev \
  && sudo ip addr add 10.123.0.1/24 dev jveth0 && sudo ip link set jveth0 up \
  && sudo ip -n jdev addr add 10.123.0.2/24 dev jveth1 && sudo ip -n jdev link set jveth1 up && sudo ip -n jdev link set lo up \
  && sudo ip -n jdev route add default via 10.123.0.1 \
  && sudo mkdir -p /etc/netns/jdev && echo 'nameserver 8.8.8.8' | sudo tee /etc/netns/jdev/resolv.conf >/dev/null"
# 测试机上有 docker 时 FORWARD 默认 DROP，会挡住设备的转发流量（安装脚本会提示）；只为测试网卡临时放行
ssh_ "if sudo iptables -S FORWARD 2>/dev/null | grep -q '^-P FORWARD DROP'; then sudo iptables -I FORWARD -i jveth0 -j ACCEPT && sudo iptables -I FORWARD -o jveth0 -j ACCEPT; fi"
ns() { echo "sudo ip netns exec jdev $*"; }
check "设备查 8.8.8.8 被劫持，得到 fake-ip" "$(ns getent hosts www.baidu.com) | grep -q '^198\.18\.'"
check "设备访问网站（经小主机直连）成功" "$(ns curl -s -m 10 -o /dev/null -w '%{http_code}' http://www.baidu.com) | grep -q 200"
check_not "设备访问 1.1.1.1 命中拒绝规则" "$(ns curl -s -m 5 -o /dev/null http://1.1.1.1)"

echo "== 热加载不重建 TUN、不断开设备的下载（连续应用 5 次规则修改）"
ssh_ "sudo ip netns exec jdev sh -c 'curl -s -m 40 --limit-rate 400k -r 0-5999999 -o /dev/null -w \"%{http_code} %{size_download}\" https://mirrors.aliyun.com/ubuntu/ls-lR.gz > /tmp/jdl.out 2>&1; echo \" rc=\$?\" >> /tmp/jdl.out' >/dev/null 2>&1 &"
sleep 3
for i in 1 2 3 4 5; do
  api_call PUT /api/rules "$(rules "10.25$i.0.0/16")" "$(version)" | grep -q version || fail "第 $i 次保存"
  apply "第 $i 次" || fail "第 $i 次应用"
  sleep 1
done
idx_after="$(ssh_ cat /sys/class/net/$tun/ifindex)"
[ "$idx_before" = "$idx_after" ] && ok "TUN 网卡没有重建（ifindex $idx_before）" || fail "TUN 网卡被重建：$idx_before → $idx_after"
for i in $(seq 40); do ssh_ "sudo test \$(wc -l < /tmp/jdl.out) -ge 2" 2>/dev/null && break; sleep 1; done
dl="$(ssh_ "sudo cat /tmp/jdl.out | tr '\n' ' '")"
echo "$dl" | grep -q '^206 6000000 *rc=0' && ok "热加载期间设备的长下载没有中断（$dl）" || fail "下载中断：$dl"

echo "== 关闭 TUN 后恢复"
out="$(api_call PUT /api/base-settings "${base/\"enable\":true/\"enable\":false}" "$(version)")"; echo "$out" | grep -q version || fail "关闭 TUN：$out"
apply "关闭 TUN" && ok "应用成功（关闭 TUN）" || fail "关闭 TUN 失败"
sleep 2
check "TUN 网卡已删除" "! ip link show $tun"
check "本机访问 1.1.1.1 恢复直连" "curl -s -m 5 -o /dev/null http://1.1.1.1"
done=1
echo "全部通过：$pass 项"
