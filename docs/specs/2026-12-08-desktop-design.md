# M5 macOS 桌面客户端设计

日期：2026-12-08　状态：已确认（2026-12-08）　对应：决策 D17（本设计修订其中“SMAppService、签名公证”部分）、[桌面客户端](../design/desktop.md)、开发文档 M5

## 1. 为什么做、做成什么样

在自己的 Mac 上本机运行内核、接管本机全部流量，出门在外不依赖家里的旁路由也能分流。**只给用户本人用**，不对外发布。

- 必须覆盖：浏览器、GUI 应用，以及**终端、命令行工具、不认系统代理的应用**，所以第一阶段就要有 TUN。
- Mac 自己分流，在家时网关也不指向旁路由，**不做网络环境感知**（不按 Wi-Fi / 网关自动停用）。
- 配置与旁路由**各自独立**（D17）；可以用现有“导入备份”把家里的配置复制一份作起点，之后互不影响。
- 界面复用同一套前端。

### 目标

1. 一个 `.app`：托盘常驻、开机自启，退出 App 即关闭代理。
2. TUN 透明代理和系统代理，各自独立开关，托盘菜单可直接切换。
3. 配置编辑、应用、历史、运行时页面与旁路由版功能一致（旁路由专属功能除外，见第 6 节）。
4. 任何异常（App 崩溃、管理服务崩溃、强制退出、休眠唤醒）后，Mac 网络不会“断网卡死”：系统代理能被恢复，TUN 路由随内核退出撤掉。

### 非目标

- 签名公证、Apple Developer 账号、SMAppService、Mac App Store。
- 静默自动更新（只提示有新版本）。
- 按网络环境自动启停。
- sing-box（随 M6，桌面端第一阶段只支持 mihomo）。
- Intel Mac 以外的平台、Windows、Linux 桌面。Intel 是否支持见第 10 节。
- 导出 / 公网订阅端口、内核在线更新。

### 反目标（技术上能跑但算失败）

- 管理服务以 root 运行，或 helper 能执行任意命令。
- App 崩溃后系统代理仍指向已经不存在的端口，用户需要手动去系统设置里关。
- 管理服务自身的请求（订阅预检、出口探测）被自己的 TUN 再代理一次。
- 为桌面端在业务代码里写 `if desktop` 分支（应经 `KernelController`、`DirectDialer`、配置项、能力声明区分）。

## 2. 约束

- AGENTS.md 全部红线。重点：红线 6（管理服务挂了不影响代理）、9（管理服务不写内核二进制目录）、11（直连经 `DirectDialer`）、13（禁止 CGO，路径地址可配置）、14（管理服务非 root）。
- 管理服务 Go 代码零 CGO；Tauri 壳是 Rust，不受此限制，但壳里只放壳该做的事。
- 自用：ad-hoc 签名，首次打开右键“打开”放行一次。
- 内核行为结论以本地实测为准（mihomo 固定版本 + 本机 macOS 版本）。

## 3. 方案取舍

| 方案 | 做法 | 取舍 |
|---|---|---|
| **A. Tauri 拉起管理服务（选定）** | App 启动时以子进程拉起 `junction serve`（随机端口 + token），退出 App 等于关闭代理 | 与 D17 一致；退出语义清楚；订阅刷新、看门狗随常驻托盘的 App 运行；需要引入 Rust/Tauri 工具链 |
| B. 管理服务做用户级 LaunchAgent | Tauri 只管窗口和托盘 | 关 App 后定时任务仍跑；但多一份 launchd 配置，端口和 token 要靠文件发现，“退出即关代理”变模糊 |
| C. 不要壳 | LaunchAgent + 浏览器打开管理页 | 最省事；没有托盘，且 Go 写菜单栏需要 CGO（违反红线 13） |

用户选 A（2026-12-08）。

特权部分的取舍（用户确认只自用后的调整）：不走 SMAppService（没有开发者签名基本注册不了），改为**首次需要时弹一次管理员密码框，安装 root 的 launchd 守护进程（helper）**，与 native 的 `install.sh` 思路一致。

## 4. 架构

```
Junction.app（用户身份）
├── Tauri 壳（Rust）：托盘菜单、窗口、开机自启、检查新版本、拉起并监管管理服务
│     └── WebView：同一套前端，接口地址与 token 由壳注入
└── junction serve（子进程，用户身份，127.0.0.1:随机端口）
      ├── KernelController = Helper 实现 ──本机 unix socket──┐
      └── DirectDialer = 绑定物理网卡                          │
                                                               ▼
/Library/PrivilegedHelperTools/junction-helper（root，launchd 守护进程）
      └── mihomo（helper 的子进程，root：TUN 需要）
```

### 4.1 组件职责

**Tauri 壳**
- 启动：选一个空闲端口、生成随机 token，以环境变量拉起 `junction serve`，等健康检查通过后打开窗口（或只在托盘）。
- 管理服务意外退出：自动重新拉起（短时间内连续失败就停下并在托盘提示）。管理服务不在时代理照常（内核在 helper 下）。
- 托盘菜单：TUN 开关（经“只改 TUN 的版本 + 立即应用”，有未应用草稿时禁用，见第 10 节）、系统代理开关（运行时状态）、当前出口 / 分组的快速切换（第一阶段可只做前两项 + 打开主窗口 + 退出）、状态指示。
- 开机自启：登录项（Login Item），用户可关。
- 新版本提示：查 GitHub Releases，有新版本时托盘提示，点开下载页，不自动替换。
- 退出：调管理服务“关闭代理”（停内核、关系统代理），再结束管理服务。

**管理服务（`junction serve`）**
- 与旁路由同一份二进制（darwin 交叉编译，无 CGO），按配置选择实现：`CONTROLLER=helper`、新的拨号器、桌面端的能力声明。
- 认证：壳注入的 token 代替密码登录（见 4.3）。
- 数据目录：`~/Library/Application Support/Junction/`（数据库、内核配置、订阅缓存、内核数据目录），与 native / docker 的目录结构一致。

**helper（root）**
- 只接受一组白名单操作，参数严格校验，不执行 shell、不接受任意路径：
  - `start` / `stop` / `restart` 内核（内核二进制固定为 App 包内或 helper 安装目录里的那一份，配置目录固定为用户数据目录下的内核配置路径）
  - `status`（运行状态、PID、重启次数）
  - `set-system-proxy` / `clear-system-proxy`（对所有活动网络服务）
- 监管内核：内核异常退出时按退避重启；记录重启次数供看门狗页面使用。
- 认证调用方：unix socket 文件属主为安装 helper 时的用户、权限 0600，并在连接上校验对端 uid（`LOCAL_PEERCRED`）等于该用户。
- 清理：helper 启动时、以及管理服务和壳都消失且用户已退出 App 时，按记录的状态恢复系统代理。
- helper 用 Go 写（`cmd/junction-helper` 或 `junction helper` 子命令），无 CGO；系统代理通过调用 `networksetup` 实现（固定参数，不经 shell）。

### 4.2 内核

- mihomo 二进制随 App 打包（版本与旁路由当前固定版本一致），**随 App 升级**：安装 / 升级 helper 时复制到 root 所有目录并校验 sha256，root 只执行这一份；桌面端隐藏内核在线更新（能力声明置灰，原因“桌面版随 App 更新内核”）。满足红线 9。
- 内核以 root 运行（TUN 需要），配置文件由管理服务写入用户数据目录，内核只读取；配置唯一写入者仍是管理服务（红线 1）。
- 热加载仍走内核 API（`PUT /configs`，经 `secret`），与旁路由一致。
- 内核 API 只绑 127.0.0.1，`secret` 由管理服务生成，不下发浏览器。

### 4.3 认证

- 壳生成 token → 环境变量传给管理服务 → 注入 WebView（作为请求头或首次换取会话 Cookie，由实现者定，保持前端 `src/api/` 唯一出口）。
- 桌面端不显示登录页、不设密码；管理端口只绑 127.0.0.1。
- 本机其他进程拿不到 token 就无法调用接口。

### 4.4 管理服务绕开 TUN

- Linux 上靠 `exclude-uid`。macOS 上预期不支持（需实测确认），改为 `DirectDialer` 在 macOS 上**绑定物理网卡**（`IP_BOUND_IF`，经 `syscall.SetsockoptInt`，无需 CGO）。
- 需要同时解决：自身 DNS 解析也走物理网卡（不被 TUN 的 dns-hijack 截走）；网卡切换（Wi-Fi ↔ 有线、休眠唤醒）时重新选择默认物理网卡。
- 需要代理的请求照旧显式发到内核代理端口（红线 11）。

### 4.5 系统代理与异常恢复

- 系统代理设为内核的 `mixed-port`（HTTP + HTTPS + SOCKS），跳过列表含局域网和本机地址。
- 开启前记录原始设置；关闭和清理时恢复到原始设置，而不是一律清空。
- 异常路径：
  - 管理服务崩溃：壳重新拉起，代理不受影响。
  - 壳崩溃 / 被强制退出：管理服务随之退出（父进程消失检测），内核和系统代理继续工作；下次打开 App 时接管现状。是否在壳崩溃时主动关闭代理由实现者按实测体验决定，但不能出现“系统代理指向已停止的端口”。
  - 内核退出：helper 重启内核；内核无法启动时 helper 清除系统代理，避免整机无网。
- 休眠唤醒：唤醒后看门狗探测内核；TUN 路由和 DNS 在唤醒、切网后是否正常需实测。

## 5. 对现有代码的改动面

| 位置 | 改动 |
|---|---|
| `internal/controller` | 新增 `*Helper` 实现（unix socket 客户端），`CONTROLLER=helper` 选择 |
| `internal/dialer` | 新增 darwin 绑定物理网卡的实现及默认网卡探测；Linux 行为不变 |
| `internal/config` | 新增桌面相关配置：token、helper socket 路径、隐藏 / 置灰的功能集合（或一个“部署形态”能力声明） |
| `internal/httpapi` | token 认证方式；能力声明里加入桌面端不支持的功能 |
| `internal/kernel/mihomo` 渲染 | macOS 下 TUN 渲染不写 `exclude-uid` / `auto-redirect` 等 Linux 专属项；DNS 监听按桌面端默认 |
| `cmd/` | helper 入口；helper 安装 / 卸载子命令（由壳在需要时以管理员权限调用） |
| `desktop/`（新目录） | Tauri 工程：壳、托盘、打包脚本 |
| `web/` | 接口基础地址与 token 由运行环境注入（[前端 › demo 转正式](../development/frontend.md)第 4 条）；按能力声明隐藏桌面端不适用的页面和入口 |
| CI | 新增 macOS runner 打包 `.dmg`（ad-hoc 签名），与发行包同一版本号挂到 Release |

## 6. 旁路由专属功能在桌面端的处理

| 功能 | 桌面端 |
|---|---|
| 公网访问 / 订阅端口 / 导出 | 隐藏 |
| 内核在线更新、自动更新空闲时段 | 置灰，说明“桌面版随 App 更新内核” |
| 密码登录 / 修改密码 | 隐藏（token） |
| 看门狗、自动重启 | 保留，经 helper 重启 |
| 备份导出 / 导入 | 保留（这也是从旁路由复制配置的途径） |
| 局域网相关设置（监听局域网地址、DNS 53 端口对外） | 隐藏或改为本机默认 |
| TUN | 支持（与 docker 不同） |

## 7. 迭代拆分（每个 1～3 天，按顺序）

| 迭代 | 交付 | 验收 |
|---|---|---|
| I1 实测 | 在本机固定 mihomo 版本上实测：`exclude-uid` 在 macOS 是否生效；`IP_BOUND_IF` 绑定物理网卡能否绕开 TUN（TCP + DNS）；TUN 开启 / 关闭 / 内核被杀后路由和 DNS 是否恢复；休眠唤醒、切网后 TUN 是否正常 | 结论写入[待实测项与实测结论](../design/measurements.md)（注明内核版本和 macOS 版本）；如果绑定网卡不可行，停下来与用户重新讨论 |
| I2 拨号器 | darwin `DirectDialer` 绑定物理网卡 + 默认网卡探测 | 单测（可注入网卡列表）；集成测试在开 TUN 时预检直连成功 |
| I3 helper | `junction-helper`：白名单操作、对端 uid 校验、内核监管与退避、安装 / 卸载 | 单测（假内核、假 networksetup）；本机实测装卸、非本人 uid 被拒 |
| I4 控制器 | `controller.Helper`、`CONTROLLER=helper`；macOS TUN 渲染（无 Linux 专属项）；golden + 真实 `mihomo -t` | 单测 + 集成测试：经 helper 启停、热加载、看门狗重启 |
| I5 系统代理 | 开启 / 恢复原始设置 / 异常清理；内核起不来时清除 | 单测 + 本机实测各异常路径 |
| I6 壳 | Tauri 工程：拉起 / 重拉管理服务、token 注入、窗口、退出即关闭代理 | 本机运行，前端各页面可用；e2e 在浏览器里用 token 方式跑一遍核心流程 |
| I7 托盘与自启 | 托盘菜单（TUN、系统代理开关、状态、打开窗口、退出）、登录项 | 本机实测 |
| I8 能力与界面 | 按第 6 节隐藏 / 置灰，说明原因；手机宽度不受影响 | e2e 覆盖桌面形态下的页面差异 |
| I9 打包发布 | CI 在 macOS runner 打 `.dmg` 挂到 Release；App 内检查新版本提示 | CI 产物在本机安装运行 |

## 8. 测试

- 单元测试遵循 AGENTS.md 6.4：helper、控制器、拨号器均用假实现，不依赖真实 root、TUN、networksetup。
- 集成测试（`//go:build integration`）：真实 mihomo 经 helper 启停与热加载；需要 root 的部分标记为本机手动实测，结论记入进度日志。
- 端到端：现有 `make e2e` 继续在 Linux / 浏览器下跑；新增桌面形态（token 认证 + 能力声明）的页面用例。Tauri 壳本身不做自动化 e2e，靠本机实测清单。
- 手动实测清单（每次发版前）：首次安装 helper、TUN 开关、系统代理开关、退出 App 后网络恢复、强制结束 App / 管理服务 / 内核后的表现、休眠唤醒、Wi-Fi 切换。

## 9. 文档同步（随实现进行）

- `docs/decisions/README.md` 新增一条决策：桌面端只自用，不签名公证、不用 SMAppService，helper 以 launchd 守护进程经管理员授权安装；内核随 App 升级；管理服务由 Tauri 拉起（方案 A）。D17 标注“部分被取代”。
- `docs/design/README.md` 第 16 节按本文更新；第 17 节加入 I1 实测项。
- `docs/development/README.md` M5 任务改为第 7 节的迭代表；仓库结构加入 `desktop/` 和 helper。

## 10. 设计时的决定

**用户已定（2026-12-08）**
- TUN 留在配置快照里。托盘切换 = 生成只改 TUN 的版本并立即应用（历史记一条“托盘：开启 / 关闭 TUN”）；有未应用草稿时托盘开关禁用，提示去窗口处理，不连带应用草稿。系统代理是本机运行时状态，不进快照、历史和备份。
- 接受升级时重新输入管理员密码：helper 与内核复制到 root 所有目录并校验 sha256，root 不执行用户可写位置的二进制；只有 helper 或内核有变化的版本才需要重新授权。

**我的决定（可推翻）**
- App 启动（含开机自启）时恢复退出前的 TUN 与系统代理状态。
- 退出 App 后 helper 继续常驻；设置页提供“卸载 helper”（停内核、恢复系统代理、删除守护进程和 root 目录）。
- 内核运行目录（配置副本、`cache.db`、geo 数据库）归 root，位于 `/Library/Application Support/Junction/`；管理服务写好配置后经 helper 的 `start` / `reload` 由 helper 复制到运行目录。管理服务的 `-t` 校验使用用户数据目录下的独立内核数据目录，geo 数据库因此各下一份；helper 不提供“校验配置”操作。
- `pre-release` 推送也产出 `.dmg`（rc 版本）；App 内新版本提示按当前安装的通道比较（rc 装机提示 rc 与正式版，正式版只提示正式版）。

## 11. 留给实现者的

- Tauri 版本、托盘图标样式（沿用 `Logo.vue` 图形）。
- token 走请求头还是换取会话 Cookie。
- helper 安装方式的具体实现（`osascript` 管理员权限、或壳调用 `junction helper install` 经授权）。
- 壳崩溃时是否主动关闭代理（约束：不能留下指向已停止端口的系统代理）。
- 是否同时出 Intel（amd64）包：默认只出 Apple Silicon，交叉编译不费事的话可以顺带出 universal。
- 托盘里是否做分组 / 节点快速切换（第一阶段可以不做）。
