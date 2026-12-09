# M5-I1 macOS TUN 实测 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 在本机（macOS 26.6.2 arm64，mihomo v1.19.34）实测管理服务能否绕开 TUN，以及 TUN 在异常和休眠切网后的恢复情况，把结论写进[待实测项与实测结论](../design/measurements.md)，作为 M5-I2～I5 的依据。

**Architecture:** 一个只用于实测的 Go 小工具 `bindprobe`（可选绑定网卡做 DNS + HTTP 请求，打印结果），加一个以 root 运行的脚本 `test/system/darwin-tun.sh`。脚本起真实 mihomo（TUN + auto-route + DNS 劫持，规则拒绝测试目标），对比“不绑网卡 / 绑物理网卡 / exclude-uid”三种情况的结果，再测杀内核后的恢复；`hold` 模式供手动休眠和切换 Wi-Fi 时持续观察。不改任何 `internal/` 代码。

**Tech Stack:** Go 1.26（无 CGO，`golang.org/x/sys` 不需要，`syscall` 足够）、bash、mihomo v1.19.34 darwin-arm64、`route` / `netstat` / `scutil` / `networksetup`。

**Spec:** `docs/specs/2026-12-08-desktop-design.md`（第 4.4 节、第 7 节 I1）

## Global Constraints

- 禁止 CGO；工具只在 `//go:build darwin` 下编译。
- 结论注明内核版本与平台：`mihomo v1.19.34 darwin/arm64，macOS 26.6.2`。
- 实测会接管本机流量：脚本退出（含 Ctrl-C、出错）时必须停掉内核并撤掉它加的路由，本机网络恢复原状。
- 注释、输出文案、提交说明用中文；不留调试代码。
- 测试目标只用公共地址 `captive.apple.com`（HTTP），不依赖其他外网服务；DNS 服务器取实测前系统当前的第一个 nameserver。
- 分支：从合入了 `docs/m5-desktop-design` 之后的最新 `pre-release` 拉 `test/M5-I1-darwin-tun`。

## Review Focus

1. **脚本中途失败或被 Ctrl-C**：期望本机网络照常（默认路由仍指向物理网卡、没有残留的 utun 路由、DNS 设置不变）。→ Task 2 Step 4 用“启动后立即 kill 脚本”验证。
2. **内核被 `kill -9`**：mihomo 来不及撤路由时，期望脚本记录到残留并在清理时删掉，结论里写清“残留了什么”。→ Task 2 的 E4。
3. **Go 在 darwin 无 CGO 时默认解析器走系统 libSystem**，绑网卡对它无效：期望结论区分“默认解析器”和“PreferGo + 绑定拨号的解析器”两种结果。→ Task 2 的 E3。
4. **TUN 开启后 `route get default` 可能指向 utun**：期望记录开 TUN 时默认路由与路由表的样子，供 I2 决定如何找物理网卡。→ Task 2 的 E2 附带记录。
5. **IPv6**：本机有 IPv6 时绑定 IPv4 选项不影响 v6 连接，期望工具对 v6 用 `IPV6_BOUND_IF`。→ Task 1 单测覆盖 tcp6 回环。

---

### Task 1: bindprobe 工具

**Files:**
- Create: `test/system/darwin/bindprobe/main.go`
- Create: `test/system/darwin/bindprobe/bind.go`
- Test: `test/system/darwin/bindprobe/bind_test.go`

**Interfaces:**
- Produces（命令行，供 Task 2 调用）：
  `bindprobe [-iface <名称>] [-dns <ip:53>] [-timeout 5s] <http URL>`
  - `-iface` 空 = 不绑网卡；非空 = TCP 与 DNS 都绑到该网卡。
  - `-dns` 空 = `net.DefaultResolver`；非空 = `PreferGo` 解析器，查询发往该服务器（`-iface` 非空时也绑网卡）。
  - 成功输出一行 `ok resolved=<逗号分隔 IP> local=<本地地址> remote=<远端地址> status=<HTTP 状态码>`，退出码 0；失败输出 `fail stage=<resolve|dial|http> err=<错误>`，退出码 1。
- Produces（包内）：
  - `func boundControl(ifIndex int) func(network, address string, c syscall.RawConn) error`：对 `tcp4`/`udp4` 设 `IP_BOUND_IF`，对 `tcp6`/`udp6` 设 `IPV6_BOUND_IF`（`syscall.IPPROTO_IPV6`, 值 `125`，syscall 包没有常量时用此值），其他网络返回错误。
  - `func newResolver(ifIndex int, dns string) *net.Resolver`：`ifIndex == 0` 表示不绑。

- [ ] **Step 1: 写失败的测试** `bind_test.go`（`//go:build darwin`），表驱动：

```go
func TestBoundControl(t *testing.T) {
	lo, _ := net.InterfaceByName("lo0")
	cases := []struct{ name, network, listen string; idx int; ok bool }{
		{"v4 绑 lo0 连回环", "tcp4", "127.0.0.1:0", lo.Index, true},
		{"v6 绑 lo0 连回环", "tcp6", "[::1]:0", lo.Index, true},
		{"绑不存在的网卡", "tcp4", "127.0.0.1:0", 9999, false},
	}
	// 每个用例：net.Listen(network, listen)；net.Dialer{Control: boundControl(idx), Timeout: time.Second}.Dial(network, ln.Addr().String())；
	// 断言 err == nil 与 ok 一致
}
func TestNewResolverUnbound(t *testing.T) { /* newResolver(0, "") 返回 net.DefaultResolver */ }
```

- [ ] **Step 2: 运行确认失败**

Run: `go test ./test/system/darwin/bindprobe/`
Expected: FAIL，`undefined: boundControl`

- [ ] **Step 3: 实现** `bind.go`（`boundControl`、`newResolver`）与 `main.go`（解析参数 → 解析域名 → 用绑定的 `net.Dialer` 拨第一个 IP 的 80 端口 → `http.Client` 用该连接发 GET，`Host` 保持原域名 → 按上面的格式输出）。`main.go` 的 `-iface` 用 `net.InterfaceByName` 取 index。

- [ ] **Step 4: 运行确认通过并静态检查**

Run: `go test ./test/system/darwin/bindprobe/ && go vet ./test/system/darwin/... && gofmt -l test/system/darwin`
Expected: PASS，`gofmt` 无输出

- [ ] **Step 5: 不开 TUN 时手动冒烟**

Run: `go build -o /tmp/bindprobe ./test/system/darwin/bindprobe && /tmp/bindprobe http://captive.apple.com/hotspot-detect.html && /tmp/bindprobe -iface en0 -dns "$(scutil --dns | awk '/nameserver\[0\]/{print $3; exit}'):53" http://captive.apple.com/hotspot-detect.html`
Expected: 两行都是 `ok ... status=200`（无线网卡不是 `en0` 时换成 `route -n get default` 显示的网卡）

- [ ] **Step 6: 提交**

```bash
git add test/system/darwin/bindprobe
git commit -m "test(M5-I1): 绑定网卡的实测小工具 bindprobe"
```

---

### Task 2: 实测脚本 `darwin-tun.sh`

**Files:**
- Create: `test/system/darwin-tun.sh`

**Interfaces:**
- Consumes: Task 1 的 `bindprobe` 命令行。
- Produces: `sudo -A test/system/darwin-tun.sh <mihomo 路径> <bindprobe 路径> [run|hold]`（默认 `run`）。输出每项实测一行 `E<n> <名称>：<结论>`，以及原始证据（路由表、日志片段）存到 `$dir`，结束时打印该目录（脚本退出时不删，便于写结论）。

脚本要点（风格沿用 `test/system/tun-reload.sh`：`set -u`、`trap cleanup EXIT`、`mktemp -d`）：
- 开始前记录：物理网卡 `phy`（`route -n get default` 的 interface）、DNS 服务器（`scutil --dns` 第一个 nameserver）、`captive.apple.com` 的真实 IP、`netstat -rn` 全量、`ifconfig -l`。
- 内核配置：`mixed-port: 17388`、`external-controller: 127.0.0.1:19388`、`secret`；`tun: {enable: true, stack: system, auto-route: true, auto-detect-interface: true, dns-hijack: [any:53]}`；`dns: {enable: true, listen: 127.0.0.1:1053, enhanced-mode: fake-ip, nameserver: [<实测前的 DNS 服务器>]}`；规则 `DOMAIN,captive.apple.com,REJECT`、`IP-CIDR,<真实 IP>/32,REJECT,no-resolve`、`MATCH,DIRECT`。
- 以普通用户跑探测：`sudo -u "$SUDO_USER" <bindprobe> ...`。
- 就绪判断：API `/version` 可用且出现新的 utun 网卡。

实测项：

| 编号 | 做法 | 记录 |
|---|---|---|
| E0 对照 | 开 TUN 后不绑网卡请求 | 期望 `fail`（证明流量被 TUN 接管并被拒绝）；否则后续结论无效，脚本退出 |
| E1 exclude-uid | 配置加 `exclude-uid: [$SUDO_UID]` 重启内核，不绑网卡请求 | `ok` = macOS 上生效；同时 grep 内核日志里与 exclude-uid 相关的提示 |
| E2 绑定 TCP | `-iface $phy`，解析用实测前记下的真实 IP（`-dns` 指向实测前 DNS，绑网卡） | `ok` 且 `local` 是物理网卡地址 = 绑定网卡能绕开 TUN；同时保存开 TUN 时的 `route -n get default`、`netstat -rn -f inet` |
| E3 DNS | ① 默认解析器：`bindprobe -iface $phy`（不给 `-dns`）看 `resolved` 是否落在 `198.18.0.0/15`；② `-iface $phy -dns <DNS>:53` 看是否是真实 IP | 区分两种解析器是否被 DNS 劫持 |
| E4 恢复 | ① SIGTERM 停内核；② 重新起内核后 `kill -9` | 每次停后 2 秒对比开始前的路由表与 utun 列表，列出残留；不绑网卡请求是否恢复 `ok`；残留路由由清理函数删除 |

`hold` 模式：起内核后每 10 秒打印一行 `时间 默认路由网卡 utun是否在 E0结果 E2结果`，直到 Ctrl-C；用于手动休眠（`pmset sleepnow`）和关开 Wi-Fi。

`cleanup`：结束内核；对比开始时的 `netstat -rn`，用 `route -n delete` 删掉新增且仍存在的路由；打印“网络已恢复”或残留明细。

- [ ] **Step 1: 写脚本**，按上表实现 `run` 与 `hold`。

- [ ] **Step 2: 语法检查**

Run: `bash -n test/system/darwin-tun.sh && (command -v shellcheck >/dev/null && shellcheck test/system/darwin-tun.sh || true)`
Expected: 无输出

- [ ] **Step 3: 跑一遍 `run`**

Run: `make build >/dev/null; go build -o /tmp/bindprobe ./test/system/darwin/bindprobe && sudo -A test/system/darwin-tun.sh "$PWD/.cache/kernels/mihomo" /tmp/bindprobe run`
Expected: E0 为 `fail`；E1～E4 各有一行结论；最后打印“网络已恢复”和证据目录

- [ ] **Step 4: 中断安全（Review Focus 1、2）**

Run: 再次 `run`，在 E0 之后按 Ctrl-C；然后执行 `route -n get default | grep interface; ifconfig -l; curl -sI http://captive.apple.com | head -1`
Expected: 默认路由网卡与开始前相同、没有新增 utun、`HTTP/1.1 200`

- [ ] **Step 5: 提交**

```bash
git add test/system/darwin-tun.sh
git commit -m "test(M5-I1): macOS TUN 绕开与恢复的实测脚本"
```

---

### Task 3: 手动实测、记录结论、合入

**Files:**
- Modify: `docs/design/measurements.md`（“实测结论”末尾追加 macOS 一组）
- Modify: `docs/milestones/M5.md`（I1 勾选）
- Modify: `docs/progress/README.md`（“当前”）、`docs/progress/log.md`（进度日志）
- Modify: `docs/specs/2026-12-08-desktop-design.md`（第 4.4 节按结论更新；不可行时不改设计，见 Step 3）

- [ ] **Step 1: 休眠与切网（需要用户在电脑前）**

Run: `sudo -A test/system/darwin-tun.sh "$PWD/.cache/kernels/mihomo" /tmp/bindprobe hold`，期间依次：`pmset sleepnow` 后唤醒；关闭再打开 Wi-Fi；（有条件时）切换到另一网络或手机热点。
Expected: 每次操作后 1 分钟内的输出能看出 utun 是否还在、E0 是否仍为 `fail`（TUN 仍接管）、E2 是否仍为 `ok`、默认路由网卡是否变化

- [ ] **Step 2: 写结论到 `docs/design/measurements.md`**，标题行：`**macOS TUN**（mihomo v1.19.34 darwin/arm64，macOS 26.6.2，2026-12-xx，`test/system/darwin-tun.sh`）`，逐条写 E1～E4 与休眠切网的结果、开 TUN 时默认路由的样子、kill -9 的残留。

- [ ] **Step 3: 判定**
  - E2 与 E3②都为 `ok`：在[桌面版设计 4.4 节](../specs/2026-12-08-desktop-design.md)写明 I2 的做法（绑定物理网卡 + PreferGo 绑定解析器、物理网卡的找法），继续。
  - 任一为 `fail` 且 E1 也不生效：停下，向用户汇报结论和可选方案，不进入 I2。

- [ ] **Step 4: 勾选 `milestones/M5.md` 的 I1，`progress/log.md` 追加日志**（范围、实测结果、没测什么，例如是否测了有线网卡和热点）

- [ ] **Step 5: 提交、推送、合入**

```bash
git add docs/
git commit -m "docs(M5-I1): 记录 macOS TUN 绕开与恢复的实测结论"
git push -u origin test/M5-I1-darwin-tun
```
等 CI 通过后按 AGENTS.md 8.2 合入 `pre-release` 并推送，向用户汇报。
