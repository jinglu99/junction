#!/usr/bin/env bash
# docker 部署的系统测试（M8）：在本机（装了 docker 的 Linux，CI 用 GitHub 的 ubuntu runner）运行一个镜像，验证
# s6 监管与控制、权限边界、不支持 TUN、经 s6 更新服务在线更新内核、数据目录在 docker 与 native 之间迁移。
# 用法：IMAGE=junction:test test/system/docker.sh
# 会占用本机 127.0.0.1 的 18080、18090、18091 和内核的 7890、9090、1053 端口；GITHUB_TOKEN（可选）用于在线更新时读发布信息。
set -euo pipefail

image="${IMAGE:?未设置 IMAGE}"
root="$(cd "$(dirname "$0")/../.." && pwd)"
# shellcheck source=/dev/null
. "$root/deploy/kernels.lock"
other="$MIHOMO_PREVIOUS_VERSION"
pw=docker-systest-pw
api=http://127.0.0.1:18080
name=junction-systest
tmp="$(mktemp -d)"
data="$tmp/data"

ok() { echo "  ✓ $1"; }
fail() {
  echo "  ✗ $1" >&2
  docker logs --tail 80 "$name" >&2 2>&1 || true
  exit 1
}
check() { if eval "$2" >/dev/null 2>&1; then ok "$1"; else fail "$1"; fi; }
check_not() { if eval "$2" >/dev/null 2>&1; then fail "$1"; else ok "$1"; fi; }
# 等一个条件成立，最多等 $1 秒
wait_for() {
  local n="$1"; shift
  for _ in $(seq "$n"); do eval "$*" >/dev/null 2>&1 && return 0; sleep 1; done
  return 1
}
cleanup() {
  docker rm -f "$name" >/dev/null 2>&1 || true
  [ -n "${web_pid:-}" ] && kill "$web_pid" 2>/dev/null || true
  [ -n "${native_pid:-}" ] && kill "$native_pid" 2>/dev/null || true
  # 数据目录里有 root 和 10010 的文件，借容器删
  docker run --rm --entrypoint /bin/rm -v "$tmp:/t" "$image" -rf /t/data /t/native 2>/dev/null || true
  rm -rf "$tmp"
}
trap cleanup EXIT

run() {
  docker run -d --name "$name" --network host -v "$1:/data" \
    -e LISTEN_ADDR=127.0.0.1:18080 -e JUNCTION_ADMIN_PASSWORD="$pw" -e GITHUB_TOKEN="${GITHUB_TOKEN:-}" "$image" >/dev/null
  wait_for 60 "curl -sf -o /dev/null $api/" || fail "管理服务没有启动"
}
login() { curl -sf -c "$tmp/jc" -H 'Content-Type: application/json' -d "{\"password\":\"$pw\"}" "$api/api/login" >/dev/null; }
get() { curl -sf -b "$tmp/jc" "$api$1"; }
ex() { docker exec "$name" "$@"; }
exu() { docker exec -u 10010:10010 "$name" "$@"; }
kpid() { ex s6-svstat -o pid /run/service/kernel; }

# 代理端口后面放一个本机网站：初始规则是 MATCH,DIRECT，经代理能访问到它说明内核在转发
mkdir -p "$tmp/www" && echo hello > "$tmp/www/index.html"
python3 -m http.server 18091 --bind 127.0.0.1 --directory "$tmp/www" >/dev/null 2>&1 &
web_pid=$!
proxy_ok() { curl -sf -m 5 -x http://127.0.0.1:7890 http://127.0.0.1:18091/ | grep -q hello; }

echo "== 首次启动"
mkdir -p "$data"
run "$data"
login || fail "用 JUNCTION_ADMIN_PASSWORD 设置的密码登录"
ok "用 JUNCTION_ADMIN_PASSWORD 设置的密码登录"
check "页面拿到“不支持 TUN”" "get /api/state | grep -q '\"tunSupported\":false'"
wait_for 30 "get /api/kernel | grep -q '\"running\":true'" || fail "内核在运行"
ok "内核在运行"
# 版本号由看门狗探测内核后才有
wait_for 20 "get /api/kernel | grep -q '\"version\":\"$MIHOMO_VERSION\"'" || { get /api/kernel >&2; fail "内核是镜像自带的版本"; }
ok "内核是镜像自带的版本"
check "经代理端口能访问" proxy_ok
check "DNS 只在本机 1053 端口监听，不占 53" "ex grep -q 'listen: 127.0.0.1:1053' /data/mihomo/config.yaml"
check "管理服务以 uid 10010 运行" "ex sh -c 'ps -o user,args | grep \"junction serve\" | grep -v grep | grep -q ^10010'"
check "内核以 root 运行" "ex sh -c 'ps -o user,args | grep \"mihomo -d\" | grep -v grep | grep -q ^root'"
check "配置里排除了管理服务的 uid" "ex grep -q 'exclude-uid: \[10010\]' /data/mihomo/config.yaml"

echo "== 权限边界"
check "数据目录属 10010、权限 700" "test \"\$(ex stat -c '%u %a' /data)\" = '10010 700'"
check "内核目录属 root" "test \"\$(ex stat -c %u /data/kernels/mihomo/$MIHOMO_VERSION/mihomo)\" = 0"
check_not "管理服务不能写内核目录" "exu touch /data/kernels/mihomo/x"
check_not "管理服务不能改 current 链接" "exu ln -sfn x /data/kernels/mihomo/current"
check_not "管理服务不能写更新报告目录" "exu touch /run/junction/update/forged.json"
check_not "管理服务不能控制其他 s6 服务" "exu s6-svc -r /run/service/manager"
check "管理服务能读内核状态" "exu s6-svstat /run/service/kernel"

echo "== 经 s6 重启内核"
p1="$(kpid)"
check "接口重启内核成功" "curl -sf -b '$tmp/jc' -X POST $api/api/kernel/restart"
wait_for 20 "[ \"\$(kpid)\" != '$p1' ] && [ \"\$(kpid)\" != -1 ]" || fail "内核进程换了"
ok "内核进程换了"
wait_for 20 proxy_ok || fail "重启后代理恢复"
ok "重启后代理恢复"

echo "== 内核崩溃由 s6 拉起，计数"
ex s6-svc -k /run/service/kernel
wait_for 20 "[ \"\$(ex cat /run/service/kernel/restarts)\" = 1 ]" || fail "被拉起的次数记为 1"
ok "被拉起的次数记为 1"
wait_for 20 proxy_ok || fail "拉起后代理恢复"
ok "拉起后代理恢复"

echo "== 管理服务挂了不影响代理"
ex s6-svc -d /run/service/manager
# 管理服务收到 SIGTERM 后最多用 5 秒退出
wait_for 15 "! curl -sf -m 2 -o /dev/null $api/" || fail "管理服务停了"
ok "管理服务停了"
check "代理照常" proxy_ok
ex s6-svc -u /run/service/manager
wait_for 20 "curl -sf -o /dev/null $api/" || fail "管理服务恢复"
ok "管理服务恢复"
login

echo "== 开启 TUN 被拒绝"
wk="$(get /api/working)"
ver="$(printf '%s' "$wk" | python3 -c 'import json,sys; print(json.load(sys.stdin)["version"])')"
body="$(printf '%s' "$wk" | python3 -c 'import json,sys; b=json.load(sys.stdin)["snapshot"]["baseSettings"]; b["tun"]["enable"]=True; print(json.dumps(b))')"
curl -sf -b "$tmp/jc" -X PUT -H 'Content-Type: application/json' -H "If-Match: $ver" -d "$body" "$api/api/base-settings" >/dev/null || fail "保存草稿"
check "应用被拒绝并说明原因" "curl -s -b '$tmp/jc' -X POST -H 'Content-Type: application/json' -d '{}' $api/api/apply | grep -q 'docker 部署不支持 TUN'"
check "运行版本还是 #1" "get /api/state | grep -q '\"appliedRevisionId\":1'"
check "代理照常" proxy_ok
curl -sf -b "$tmp/jc" -X POST -H "If-Match: $((ver + 1))" "$api/api/discard" >/dev/null || fail "丢弃草稿"

echo "== 经 s6 更新服务在线更新内核到 $other"
out="$(curl -s -m 600 -b "$tmp/jc" -X POST -H 'Content-Type: application/json' -d "{\"kernel\":\"mihomo\",\"version\":\"$other\"}" "$api/api/kernel/update")"
printf '%s' "$out" | grep -q '"ok":true' || { echo "$out" | tail -5 >&2; fail "更新成功"; }
ok "更新成功"
check "current 指向 $other" "test \"\$(ex readlink /data/kernels/mihomo/current)\" = $other"
check "新版本属 root" "test \"\$(ex stat -c %u /data/kernels/mihomo/$other/mihomo)\" = 0"
check "内核报的是 $other" "get /api/kernel | grep -q '\"version\":\"$other\"'"
check "更新请求已被取走" "ex test ! -e /run/service/kernel-update/request/instance"
check "更新服务没有一直运行" "test \"\$(ex s6-svstat -o up /run/service/kernel-update)\" = false"
check "代理照常" proxy_ok
check_not "不合法的更新请求被忽略" "exu sh -c 'echo \"mihomo-..-direct\" > /run/service/kernel-update/request/instance && s6-svc -o /run/service/kernel-update && sleep 2 && test \"\$(s6-svstat -o exitcode /run/service/kernel-update)\" = 0'"

echo "== 重启容器：数据和内核版本保留"
docker restart "$name" >/dev/null
wait_for 60 "curl -sf -o /dev/null $api/" || fail "重启后管理服务启动"
login
wait_for 30 "get /api/kernel | grep -q '\"version\":\"$other\"'" || fail "重启后还是 $other（升级镜像不会改内核版本）"
ok "重启后还是 $other（升级镜像不会改内核版本）"
check "已应用版本保留" "get /api/state | grep -q '\"appliedRevisionId\":1'"

echo "== docker → native：拷贝数据目录，以别的用户直接运行"
docker stop "$name" >/dev/null
docker rm "$name" >/dev/null
docker run --rm --entrypoint /bin/sh -v "$tmp:/t" "$image" -c "cp -a /t/data /t/native && cp /usr/local/bin/junction /t/junction && cp -L /t/native/kernels/mihomo/current/mihomo /t/mihomo && chown -R $(id -u):$(id -g) /t/native /t/junction /t/mihomo" || fail "拷贝数据目录"
nenv=(DATA_DIR="$tmp/native" LISTEN_ADDR=127.0.0.1:18090 MIHOMO_BIN="$tmp/mihomo" KERNEL_API=http://127.0.0.1:9090 CONTROLLER=command KERNEL_CONTROL_CMD=/bin/true KERNELS_DIR="$tmp/native/kernels")
init_out="$(env "${nenv[@]}" "$tmp/junction" init 2>&1)" || fail "native 下 junction init：$init_out"
[ -z "$init_out" ] || fail "native 下 junction init 不应改写配置：$init_out"
ok "native 下 junction init 通过，配置原样保留"
env "${nenv[@]}" "$tmp/junction" serve >"$tmp/native.log" 2>&1 &
native_pid=$!
wait_for 20 "curl -sf -o /dev/null http://127.0.0.1:18090/" || { cat "$tmp/native.log" >&2; fail "native 下管理服务启动"; }
check "native 下用原密码登录，版本历史还在" "curl -sf -c '$tmp/nc' -H 'Content-Type: application/json' -d '{\"password\":\"$pw\"}' http://127.0.0.1:18090/api/login && curl -sf -b '$tmp/nc' http://127.0.0.1:18090/api/state | grep -q '\"appliedRevisionId\":1'"
kill "$native_pid"; wait "$native_pid" 2>/dev/null || true; native_pid=

echo "== native → docker：属主是别的用户的数据目录"
run "$tmp/native"
login || fail "迁移后用原密码登录"
ok "迁移后用原密码登录"
check "数据目录属主改成了 10010" "test \"\$(ex stat -c %u /data/junction.db)\" = 10010"
check "内核目录仍属 root" "test \"\$(ex stat -c %u /data/kernels/mihomo)\" = 0"
wait_for 30 "get /api/kernel | grep -q '\"running\":true'" || fail "内核在运行"
ok "内核在运行"
check "经代理端口能访问" proxy_ok

echo "全部通过"
