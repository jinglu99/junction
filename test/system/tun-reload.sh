#!/usr/bin/env bash
# T2 实测：tun 段不变时热加载是否重建 TUN 网卡。
# 在 Linux 上以 root 运行：sudo test/system/tun-reload.sh <mihomo 路径>
# 只建名为 junction-t2 的网卡，不开 auto-route / auto-redirect / DNS 劫持，不改路由、不接管流量；结束时删除。
set -u
bin="${1:?用法：tun-reload.sh <mihomo 路径>}"; dir=$(mktemp -d /tmp/junction-t2-XXXX); dev=junction-t2
api=127.0.0.1:19387; mixed=17387; secret=t2test
cleanup(){ kill $pid 2>/dev/null; wait $pid 2>/dev/null; ip link del $dev 2>/dev/null; rm -rf $dir; }
trap cleanup EXIT
conf(){ # $1=规则域名 $2=mtu
cat > $dir/$3 <<C
mixed-port: $mixed
bind-address: 127.0.0.1
allow-lan: false
external-controller: $api
secret: $secret
log-level: info
tun:
  enable: true
  device: $dev
  stack: system
  mtu: $2
  auto-route: false
  auto-redirect: false
  auto-detect-interface: false
  dns-hijack: []
rules:
  - DOMAIN,$1,REJECT
  - MATCH,DIRECT
C
}
conf a.test 9000 c1.yaml; conf b.test 9000 c2.yaml; conf c.test 1500 c3.yaml
$bin -d $dir -f $dir/c1.yaml > $dir/log 2>&1 & pid=$!
for i in $(seq 50); do curl -s -H "Authorization: Bearer $secret" http://$api/version >/dev/null && ip link show $dev >/dev/null 2>&1 && break; sleep 0.2; done
idx(){ cat /sys/class/net/$dev/ifindex 2>/dev/null || echo 无; }
echo "mihomo $($bin -v | head -1 | awk '{print $3}')；初始 ifindex=$(idx) mtu=$(cat /sys/class/net/$dev/mtu)"
probe(){ # 后台每 10ms 采样，记录不同的 ifindex
  ( end=$((SECONDS+3)); last=""; while [ $SECONDS -lt $end ]; do v=$(idx); [ "$v" != "$last" ] && echo "$v" && last=$v; sleep 0.01; done ) > $dir/probe &
  ppid=$!
}
reload(){ curl -s -o /dev/null -w "%{http_code} %{time_total}s" -X PUT -H "Authorization: Bearer $secret" -H 'Content-Type: application/json' "http://$api/configs?force=true" -d "{\"path\":\"$dir/$1\"}"; }
probe; sleep 0.3; r=$(reload c2.yaml); wait $ppid
echo "热加载（tun 不变）：HTTP $r；采样到的 ifindex 序列：$(tr '\n' ' ' < $dir/probe)"
probe; sleep 0.3; r=$(reload c3.yaml); wait $ppid
echo "热加载（改 MTU）：HTTP $r；采样到的 ifindex 序列：$(tr '\n' ' ' < $dir/probe)；之后 mtu=$(cat /sys/class/net/$dev/mtu 2>/dev/null)"
kill -0 $pid && echo "内核仍在运行" || { echo "内核已退出"; tail -5 $dir/log; }
