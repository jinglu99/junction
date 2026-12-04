#!/usr/bin/env bash
# Junction native 安装 / 升级脚本（需要 root）。
#
# 用法：
#   sudo install.sh --lan-ip 192.168.1.10 [--port 8080] [--version v0.1.0 | --package junction-...tar.gz]
#                   [--auth auto|polkit|sudoers]
# 已安装时再次运行即为升级：替换程序、保留数据和配置。
# 管理密码：首次安装时在终端上输入；非交互安装可经环境变量 JUNCTION_ADMIN_PASSWORD 传入。
set -euo pipefail

REPO="jinglu99/junction"
PREFIX_BIN=/usr/local/bin
LIB=/usr/local/lib/junction
ETC=/etc/junction
DATA=/var/lib/junction
STATE="$DATA/.install-state"
UNITS=/etc/systemd/system

lan_ip="" port=8080 version="" package="" auth=auto

die() { echo "错误：$*" >&2; exit 1; }
info() { echo "==> $*"; }

while [ $# -gt 0 ]; do
  case "$1" in
    --lan-ip) lan_ip="${2:?}"; shift 2 ;;
    --port) port="${2:?}"; shift 2 ;;
    --version) version="${2:?}"; shift 2 ;;
    --package) package="${2:?}"; shift 2 ;;
    --auth) auth="${2:?}"; shift 2 ;;
    -h|--help) sed -n '2,9p' "$0"; exit 0 ;;
    *) die "未知参数：$1（--help 查看用法）" ;;
  esac
done

# ---- 1. 检查环境 ----
[ "$(id -u)" = 0 ] || die "请用 root 运行（sudo）"
[ -d /run/systemd/system ] || die "需要 systemd；OpenWrt 等系统请用 docker 部署"
case "$(uname -m)" in
  x86_64) arch=amd64 ;; aarch64|arm64) arch=arm64 ;; armv7l|armv7*) arch=armv7 ;;
  *) die "不支持的架构：$(uname -m)" ;;
esac
command -v nft >/dev/null || echo "警告：没有找到 nft 命令，TUN 的 auto-redirect 需要内核支持 nftables" >&2
[ -c /dev/net/tun ] || echo "警告：没有 /dev/net/tun，无法开启 TUN 透明代理" >&2
case "$auth" in auto|polkit|sudoers) ;; *) die "--auth 只能是 auto、polkit 或 sudoers" ;; esac

upgrade=false
[ -x "$PREFIX_BIN/junction" ] && [ -f "$ETC/junction.env" ] && upgrade=true
if ! $upgrade && [ -z "$lan_ip" ]; then
  lan_ip="$(ip -4 route get 1.1.1.1 2>/dev/null | sed -n 's/.* src \([0-9.]*\).*/\1/p' | head -1)"
  [ -n "$lan_ip" ] || die "无法确定局域网地址，请用 --lan-ip 指定"
  info "未指定 --lan-ip，使用 $lan_ip"
fi

# ---- 2. 取得发行包并校验 ----
tmp="$(mktemp -d)"; trap 'rm -rf "$tmp"' EXIT
if [ -z "$package" ]; then
  if [ -z "$version" ]; then
    version="$(curl -fsSL "https://api.github.com/repos/$REPO/releases/latest" | sed -n 's/.*"tag_name": *"\([^"]*\)".*/\1/p' | head -1)"
    [ -n "$version" ] || die "无法获取最新版本号，请用 --version 指定"
  fi
  name="junction-$version-linux-$arch.tar.gz"
  info "下载 $name"
  curl -fsSL --retry 3 -o "$tmp/$name" "https://github.com/$REPO/releases/download/$version/$name"
  curl -fsSL --retry 3 -o "$tmp/SHA256SUMS" "https://github.com/$REPO/releases/download/$version/SHA256SUMS"
  (cd "$tmp" && grep " $name\$" SHA256SUMS | sha256sum -c --quiet -) || die "发行包校验失败"
  package="$tmp/$name"
fi
tar -xzf "$package" -C "$tmp"
src="$(find "$tmp" -mindepth 1 -maxdepth 1 -type d -name 'junction-*' | head -1)"
[ -n "$src" ] && [ -x "$src/junction" ] || die "发行包内容不完整：$package"
# shellcheck source=/dev/null
. "$src/kernels.lock"

# ---- 3. 用户与目录 ----
if ! id junction >/dev/null 2>&1; then
  info "创建系统用户 junction"
  useradd --system --home-dir "$DATA" --no-create-home --shell /usr/sbin/nologin junction
fi
install -d -o junction -g junction -m 700 "$DATA"
install -d -m 755 "$LIB" "$LIB/kernels"
install -d -o root -g junction -m 750 "$ETC"

# ---- 4. 程序 ----
$upgrade && systemctl stop junction.service 2>/dev/null || true
install -m 755 "$src/junction" "$PREFIX_BIN/junction"
install -m 755 "$src/common/kernel-run" "$LIB/kernel-run"
# 内核按版本放目录；current 只在第一次安装时指向发行包自带的版本，之后由网页在线更新切换，升级程序不降级内核。
install_kernel() { # $1=目录名 $2=版本 $3=文件
  install -d -m 755 "$LIB/kernels/$1/$2"
  [ -x "$LIB/kernels/$1/$2/$3" ] || install -m 755 "$src/$3" "$LIB/kernels/$1/$2/$3"
  [ -e "$LIB/kernels/$1/current" ] || ln -s "$2" "$LIB/kernels/$1/current"
}
install_kernel mihomo "$MIHOMO_VERSION" mihomo
install_kernel sing-box "$SINGBOX_VERSION" sing-box

# ---- 5. 环境变量 ----
if [ ! -f "$ETC/junction.env" ]; then
  sed -e "s|^LISTEN_ADDR=.*|LISTEN_ADDR=$lan_ip:$port|" "$src/native/junction.env.example" > "$ETC/junction.env"
  chown root:junction "$ETC/junction.env"; chmod 640 "$ETC/junction.env"
fi

# ---- 6. 宿主机准备（首次记录原值，卸载时恢复） ----
if [ ! -f "$STATE" ]; then
  {
    echo "ip_forward=$(sysctl -n net.ipv4.ip_forward)"
    echo "resolv_conf=$(readlink /etc/resolv.conf || echo file)"
  } > "$STATE"
  chmod 600 "$STATE"
fi
if command -v iptables >/dev/null && iptables -S FORWARD 2>/dev/null | grep -q '^-P FORWARD DROP'; then
  echo "警告：iptables 的 FORWARD 链默认丢弃（常见于装了 docker 的机器），网关指向本机的局域网设备的流量会被丢掉。" >&2
  echo "      需要透明代理时请放行局域网网卡的转发，例如：iptables -I DOCKER-USER -i <局域网网卡> -j ACCEPT" >&2
fi
echo "net.ipv4.ip_forward=1" > /etc/sysctl.d/99-junction.conf
sysctl -q -w net.ipv4.ip_forward=1
if systemctl is-active --quiet systemd-resolved; then
  install -d -m 755 /etc/systemd/resolved.conf.d
  if [ ! -f /etc/systemd/resolved.conf.d/junction.conf ]; then
    info "关闭 systemd-resolved 的 53 端口监听"
    printf '[Resolve]\nDNSStubListener=no\n' > /etc/systemd/resolved.conf.d/junction.conf
    # stub 关闭后 127.0.0.53 不再可用，本机改用 resolved 管理的上游列表
    case "$(readlink /etc/resolv.conf || true)" in
      */run/systemd/resolve/stub-resolv.conf) ln -sf /run/systemd/resolve/resolv.conf /etc/resolv.conf ;;
    esac
    systemctl restart systemd-resolved
  fi
fi

# ---- 7. systemd unit 与授权 ----
install -m 644 "$src/native/systemd/"*.service "$UNITS/"
if [ "$auth" = auto ]; then
  if [ -d /etc/polkit-1/rules.d ] || [ -d /usr/share/polkit-1/rules.d ]; then auth=polkit; else auth=sudoers; fi
fi
if [ "$auth" = polkit ]; then
  install -d -m 755 /etc/polkit-1/rules.d
  install -m 644 "$src/native/polkit/50-junction.rules" /etc/polkit-1/rules.d/50-junction.rules
  rm -f /etc/sudoers.d/junction
else
  visudo -cqf "$src/native/sudoers/junction" || die "sudoers 规则校验失败"
  install -m 440 "$src/native/sudoers/junction" /etc/sudoers.d/junction
  rm -f /etc/polkit-1/rules.d/50-junction.rules
fi
info "内核控制授权：$auth"
systemctl daemon-reload

# ---- 8. 管理密码 ----
env_run() { (set -a; . "$ETC/junction.env"; set +a; runuser -u junction -- "$PREFIX_BIN/junction" "$@"); }
# 已有数据库（升级，或卸载时保留了数据）时沿用原密码；要改密码运行 junction password。
if [ ! -f "$DATA/junction.db" ]; then
  if [ -n "${JUNCTION_ADMIN_PASSWORD:-}" ]; then
    printf '%s\n' "$JUNCTION_ADMIN_PASSWORD" | env_run password
  elif [ -t 0 ]; then
    env_run password
  else
    die "非交互安装需要用环境变量 JUNCTION_ADMIN_PASSWORD 传入管理密码"
  fi
fi

# ---- 9. 启动 ----
systemctl enable --quiet junction-init.service junction-kernel.service junction.service
# 不要 restart junction-init：内核 Requires 它，重启会连带重启内核导致断网。
systemctl start junction-init.service
systemctl start junction-kernel.service
systemctl restart junction.service
for i in $(seq 30); do
  systemctl is-active --quiet junction.service && systemctl is-active --quiet junction-kernel.service && break
  sleep 1
done
systemctl is-active --quiet junction-kernel.service || die "内核没有启动，请用 journalctl -u junction-kernel 查看"
systemctl is-active --quiet junction.service || die "管理服务没有启动，请用 journalctl -u junction 查看"

addr="$(sed -n 's/^LISTEN_ADDR=//p' "$ETC/junction.env")"
if $upgrade; then
  info "升级完成：$("$PREFIX_BIN/junction" version)。内核未重启；如需换用新内核版本，请在网页上更新内核。"
else
  info "安装完成：打开 http://$addr 登录管理页面"
fi
