#!/usr/bin/env bash
# M5-I1 实测：macOS 上管理服务能否绕开 TUN（exclude-uid / 绑定物理网卡），以及 TUN 停止后路由是否恢复。
# 以 root 运行：sudo -A test/system/darwin-tun.sh <mihomo 路径> <bindprobe 路径> [run|hold]
#   run（默认）：依次跑 E0～E4，每项打印一行结论，证据留在打印出的目录里。
#   hold：开着 TUN 每 10 秒打印一次状态，供手动休眠、切换 Wi-Fi 时观察，Ctrl-C 结束。
# 会接管本机流量；退出（含 Ctrl-C、出错）时停掉内核并删掉它留下的路由。
set -u
bin="${1:?用法：darwin-tun.sh <mihomo 路径> <bindprobe 路径> [run|hold]}"
probe="${2:?缺少 bindprobe 路径}"
mode="${3:-run}"
[ "$(id -u)" = 0 ] || { echo "需要 root：sudo -A $0 ..."; exit 1; }
user="${SUDO_USER:?请经 sudo 运行，以便用普通用户身份做探测}"; uid="${SUDO_UID:?}"
target=captive.apple.com; url="http://$target/hotspot-detect.html"
api=127.0.0.1:19388; mixed=17388; secret=m5i1test
dir=$(mktemp -d /tmp/junction-m5i1-XXXX); chmod 755 "$dir"
pid=""; dev=""

phy=$(route -n get default | awk '/interface:/{print $2}')
dns=$(scutil --dns | awk '/nameserver\[0\]/{print $3; exit}')
ips=$(dscacheutil -q host -a name $target | awk '/^ip(v6)?_address:/{print $2}' | sort -u)
[ -n "$phy" ] && [ -n "$dns" ] && [ -n "$ips" ] || { echo "取不到物理网卡 / DNS / 目标地址：phy=$phy dns=$dns"; exit 1; }
ifconfig -l | tr ' ' '\n' | sort > "$dir/ifaces.before"
netstat -rn > "$dir/routes.before"
scutil --dns | grep nameserver | sort -u > "$dir/dns.before"
echo "物理网卡 $phy，DNS $dns，目标 $target → $(echo $ips | tr ' ' ',')；mihomo $($bin -v | head -1 | awk '{print $3}')；$(sw_vers -productName) $(sw_vers -productVersion) $(uname -m)"

conf(){ # $1 = 额外的 tun 配置行
  {
    cat <<C
mixed-port: $mixed
bind-address: 127.0.0.1
allow-lan: false
external-controller: $api
secret: $secret
log-level: debug
tun:
  enable: true
  stack: system
  auto-route: true
  auto-detect-interface: true
  dns-hijack: [any:53]
$1
dns:
  enable: true
  listen: 127.0.0.1:1053
  enhanced-mode: fake-ip
  nameserver: [$dns]
rules:
  - DOMAIN,$target,REJECT
C
    for ip in $ips; do
      case $ip in *:*) echo "  - IP-CIDR6,$ip/128,REJECT,no-resolve" ;; *) echo "  - IP-CIDR,$ip/32,REJECT,no-resolve" ;; esac
    done
    echo "  - MATCH,DIRECT"
  } > "$dir/config.yaml"
}

start(){ # $1 = 额外的 tun 配置行
  conf "${1:-}"
  $bin -d "$dir" -f "$dir/config.yaml" >> "$dir/mihomo.log" 2>&1 & pid=$!
  for _ in $(seq 50); do
    dev=$(comm -13 "$dir/ifaces.before" <(ifconfig -l | tr ' ' '\n' | sort) | grep '^utun' | head -1)
    curl -s -H "Authorization: Bearer $secret" "http://$api/version" >/dev/null && [ -n "$dev" ] && return 0
    sleep 0.2
  done
  echo "内核没有就绪，日志：$dir/mihomo.log"; tail -5 "$dir/mihomo.log"; exit 1
}

stop(){ # $1 = 信号
  [ -n "$pid" ] || return 0
  kill "-$1" "$pid" 2>/dev/null; wait "$pid" 2>/dev/null; pid=""
}

leftover(){ # 打印该 utun 的残留：网卡、路由
  [ -n "$dev" ] || return 0
  ifconfig -l | tr ' ' '\n' | grep -qx "$dev" && echo "网卡 $dev 仍在"
  netstat -rn | awk -v d="$dev" '$NF==d || $(NF-1)==d {print "路由 " $0}'
}

as_user(){ sudo -u "$user" "$probe" -timeout 5s "$@" "$url" 2>&1; }
verdict(){ case "$1" in ok*) echo ok ;; *) echo fail ;; esac; }

cleanup(){
  stop TERM
  if [ -n "$dev" ]; then
    netstat -rn | awk -v d="$dev" '$NF==d || $(NF-1)==d {print $1}' | sort -u | while read -r r; do route -q -n delete "$r" >/dev/null 2>&1; done
  fi
  if [ "$(route -n get default | awk '/interface:/{print $2}')" = "$phy" ] && [ -z "$(leftover)" ]; then
    echo "网络已恢复（默认路由经 $phy，没有残留）"
  else
    echo "清理后仍有异常："; route -n get default | grep interface; leftover
  fi
  echo "证据目录：$dir"
}
trap cleanup EXIT
trap 'exit 130' INT TERM

snapshot(){ # $1 = 名称
  { route -n get default; echo; netstat -rn; echo; scutil --dns | grep nameserver | sort -u; } > "$dir/$1.txt" 2>&1
}

e0_e2(){ # 打印 E0 与 E2 的原始结果
  r0=$(as_user -dns "$dns:53"); echo "$r0" > "$dir/last-e0"
  r2=$(as_user -iface "$phy" -dns "$dns:53"); echo "$r2" > "$dir/last-e2"
  echo "E0=$(verdict "$r0") E2=$(verdict "$r2")"
}

if [ "$mode" = hold ]; then
  start
  echo "TUN 已开启（$dev），每 10 秒一行；可以休眠、切换 Wi-Fi，Ctrl-C 结束"
  while :; do
    d=$(route -n get default 2>/dev/null | awk '/interface:/{print $2}')
    u=$(ifconfig -l | tr ' ' '\n' | grep -qx "$dev" && echo 在 || echo 无)
    echo "$(date +%H:%M:%S) 默认路由=$d $dev=$u $(e0_e2)"
    sleep 10
  done
fi

start
snapshot tun-on
r=$(as_user -dns "$dns:53"); echo "$r" > "$dir/e0.txt"
echo "E0 对照（不绑网卡，DNS $dns）：$(verdict "$r") — $r"
[ "$(verdict "$r")" = fail ] || { echo "E0 应为 fail：流量没有被 TUN 接管，后续结论无效"; exit 1; }

r=$(as_user -iface "$phy" -dns "$dns:53"); echo "$r" > "$dir/e2.txt"
echo "E2 绑定 $phy（TCP + 绑定的 DNS）：$(verdict "$r") — $r"
echo "   开 TUN 时默认路由：$(route -n get default | awk '/interface:/{print $2}')（路由表见 tun-on.txt）"

r=$(as_user -iface "$phy"); echo "$r" > "$dir/e3-default.txt"
echo "E3① 绑定 $phy 但用系统默认解析器：$(verdict "$r") — $r"
case "$(cat "$dir/e2.txt")" in *resolved=198.1[89].*) e3=被劫持（假 IP） ;; ok*) e3=真实地址 ;; *) e3=解析失败 ;; esac
echo "E3② PreferGo + 绑定 $phy 的解析器：$e3"

stop TERM
start "  exclude-uid: [$uid]"
r=$(as_user -dns "$dns:53"); echo "$r" > "$dir/e1.txt"
echo "E1 exclude-uid=$uid（不绑网卡）：$(verdict "$r") — $r"
grep -i "exclude" "$dir/mihomo.log" | tail -3 | sed 's/^/   日志：/'

for sig in TERM KILL; do
  stop "$sig"; sleep 2; snapshot "after-$sig"
  left=$(leftover); r=$(as_user)
  echo "E4 SIG$sig 停内核：残留=${left:-无}；默认路由=$(route -n get default | awk '/interface:/{print $2}')；不绑网卡请求=$(verdict "$r")"
  diff "$dir/dns.before" <(scutil --dns | grep nameserver | sort -u) >/dev/null || echo "   DNS 设置与开始前不同，见 after-$sig.txt"
  [ "$sig" = TERM ] && start
done
