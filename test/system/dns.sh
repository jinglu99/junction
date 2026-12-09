#!/usr/bin/env bash
# 系统级：DNS 设置（docs/design/dns.md、docs/design/acceptance.md「国内真实 IP」）。
# 在测试机上安装后经接口配置 fake-ip + 国内域名判定 + 国内返回真实 IP + 关闭 IPv6，直接向内核的 53 端口查询。
# 测试机由 JUNCTION_TEST_HOST 指定；需要能访问阿里 / 腾讯 DoH。结束时 uninstall.sh --purge。
# 不开 TUN（劫持与透明代理见 transparent.sh）；DNS 泄漏检测需要真实节点，不在这里测。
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
remote=/tmp/junction-dns-test
cleanup() {
  ssh_ "sudo $remote/pkg/native/uninstall.sh --purge >/dev/null 2>&1; rm -rf $remote /tmp/jdc" || true
  rm -rf "$tmp"
}
trap cleanup EXIT

pass=0
ok() { echo "  ✓ $*"; pass=$((pass + 1)); }
fail() { echo "  ✗ $*" >&2; exit 1; }

echo "== 打包并安装"
(cd "$root" && make web >/dev/null && scripts/package.sh "$arch" v0.0.0-systest "$tmp" >/dev/null)
ssh_ "rm -rf $remote && mkdir -p $remote/pkg"
scp -q "$tmp"/*.tar.gz "$host:$remote/pkg.tar.gz"
ssh_ "tar -xzf $remote/pkg.tar.gz -C $remote/pkg --strip-components=1"
lan_ip="$(ssh_ "ip -4 route get 1.1.1.1 | sed -n 's/.* src \([0-9.]*\).*/\1/p'")"
api="http://$lan_ip:8080"
ssh_ "sudo JUNCTION_ADMIN_PASSWORD=systest-pw $remote/pkg/native/install.sh --package $remote/pkg.tar.gz --lan-ip $lan_ip" | tail -1

jcurl() { ssh_ "curl -s -b /tmp/jdc -c /tmp/jdc -H 'Content-Type: application/json' $*"; }
wver() { jcurl "$api/api/working" | sed -n 's/.*"version":\([0-9]*\)}$/\1/p'; }
jcurl "-d '{\"password\":\"systest-pw\"}' $api/api/login" >/dev/null

echo "== 配置：国内域名判定（手动规则集）+ 国内返回真实 IP + fake-ip + 关闭 IPv6"
jcurl "-X POST -H 'If-Match: $(wver)' -d '{\"name\":\"cn-domains\",\"behavior\":\"domain\",\"kind\":\"inline\",\"entries\":[\"+.baidu.com\",\"+.qq.com\"],\"interval\":0,\"sources\":{}}' $api/api/rulesets" | grep -q '"id"' || fail "新建规则集"
base='{"mixedPort":7890,"allowLan":true,"logLevel":"info","ipv6":false,"sniff":false,
"dns":{"listen":"0.0.0.0:53","mode":"fake-ip","fakeIpRange":"198.18.0.1/16","fakeIpFilter":["+.lan","+.local"],"preventLeak":true,
"nameservers":["https://dns.alidns.com/dns-query"],"domestic":{"ruleSets":["cn-domains"],"nameservers":["https://doh.pub/dns-query"],"realIp":true},"bootstrapNameservers":["223.5.5.5"]},
"tun":{"enable":false,"stack":"system","autoRoute":true,"autoRedirect":true,"dnsHijack":["any:53"],"excludeUid":[]}}'
base="$(echo "$base" | tr -d '\n')"
out="$(jcurl "-X PUT -H 'If-Match: $(wver)' -d '$base' $api/api/base-settings")"; echo "$out" | grep -q version || fail "保存通用设置：$out"
out="$(jcurl "-X POST $api/api/apply")"; echo "$out" | grep -q '"ok":true' && ok "应用成功" || fail "应用：$out"
sleep 2

q() { ssh_ "dig +short +time=3 +tries=2 @127.0.0.1 $*" | grep -E '^[0-9a-f.:]+$' | tail -1; }
a="$(q www.baidu.com A)"
case "$a" in 198.18.*|"") fail "国内域名应返回真实 IP，实际「$a」" ;; *) ok "国内域名 www.baidu.com 返回真实 IP（$a）" ;; esac
a="$(q www.google.com A)"
case "$a" in 198.18.*) ok "其他域名 www.google.com 返回 fake-ip（$a）" ;; *) fail "其他域名应返回 fake-ip，实际「$a」" ;; esac
a="$(q router.lan A || true)"
case "$a" in 198.18.*) fail "fake-ip 排除的 +.lan 不应返回 fake-ip（$a）" ;; *) ok "fake-ip 排除项 +.lan 不返回 fake-ip（「$a」）" ;; esac
a="$(q www.qq.com AAAA || true)"
[ -z "$a" ] && ok "关闭 IPv6 时不返回 AAAA" || fail "关闭 IPv6 仍返回 AAAA：$a"
ssh_ "sudo grep -q 'respect-rules: true' /var/lib/junction/mihomo/config.yaml" && ok "防泄漏：已渲染 respect-rules" || fail "缺少 respect-rules"

echo "== 关闭国内真实 IP 后，国内域名也返回 fake-ip"
off="${base/\"realIp\":true/\"realIp\":false}"
jcurl "-X PUT -H 'If-Match: $(wver)' -d '$off' $api/api/base-settings" | grep -q version || fail "保存"
jcurl "-X POST $api/api/apply" | grep -q '"ok":true' || fail "应用"
sleep 1
a="$(q www.baidu.com A)"
case "$a" in 198.18.*) ok "www.baidu.com 返回 fake-ip（$a）" ;; *) fail "应返回 fake-ip，实际「$a」" ;; esac
echo "全部通过：$pass 项"
