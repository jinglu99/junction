#!/usr/bin/env bash
# Junction native 卸载脚本（需要 root）。
# 默认保留数据（/var/lib/junction）、配置（/etc/junction）和用户 junction；--purge 一并删除。
# 恢复安装时记录的 ip_forward 和 systemd-resolved 设置。
set -euo pipefail

DATA=/var/lib/junction
STATE="$DATA/.install-state"
purge=false
case "${1:-}" in
  --purge) purge=true ;;
  "") ;;
  *) echo "用法：uninstall.sh [--purge]" >&2; exit 2 ;;
esac
[ "$(id -u)" = 0 ] || { echo "请用 root 运行（sudo）" >&2; exit 1; }

echo "==> 停止服务"
for u in junction.service junction-kernel.service junction-init.service; do
  systemctl disable --now --quiet "$u" 2>/dev/null || true
done
rm -f /etc/systemd/system/junction.service /etc/systemd/system/junction-kernel.service /etc/systemd/system/junction-init.service
rm -f /etc/systemd/system/junction-kernel-update@.service /etc/systemd/system/junction-kernel-update@*.service
rm -rf /run/junction
rm -f /etc/polkit-1/rules.d/50-junction.rules /etc/sudoers.d/junction
systemctl daemon-reload

echo "==> 删除程序"
rm -f /usr/local/bin/junction
rm -rf /usr/local/lib/junction

echo "==> 恢复宿主机设置"
rm -f /etc/sysctl.d/99-junction.conf
if [ -f "$STATE" ]; then
  orig_fwd="$(sed -n 's/^ip_forward=//p' "$STATE")"
  orig_resolv="$(sed -n 's/^resolv_conf=//p' "$STATE")"
  [ -n "$orig_fwd" ] && sysctl -q -w "net.ipv4.ip_forward=$orig_fwd"
  if [ -f /etc/systemd/resolved.conf.d/junction.conf ]; then
    rm -f /etc/systemd/resolved.conf.d/junction.conf
    if [ -n "$orig_resolv" ] && [ "$orig_resolv" != file ]; then
      ln -sf "$orig_resolv" /etc/resolv.conf
    fi
    systemctl restart systemd-resolved 2>/dev/null || true
  fi
  rm -f "$STATE"
fi

if $purge; then
  echo "==> 删除数据、配置和用户"
  rm -rf "$DATA" /etc/junction
  userdel junction 2>/dev/null || true
else
  echo "数据和配置已保留：$DATA、/etc/junction（重新安装会继续使用；彻底删除请加 --purge）"
fi
echo "卸载完成"
