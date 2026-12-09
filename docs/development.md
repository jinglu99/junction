# Junction · 开发文档

- 版本：v1.0（2026-12-02）
- 相关文档：[设计文档](design.md) · [决策记录](decisions.md) · [开发进度](progress.md) · [开发规范](../AGENTS.md)

---

## 1. 当前状态

| 部分 | 状态 |
|---|---|
| 设计 | 已完成评审，见 `docs/design.md` |
| 网页 demo（`web/`） | 已完成：全部页面可操作，数据由前端 mock（localStorage）模拟，用 Playwright 做过全流程回归 |
| 后端（Go 管理服务） | M4 已完成，M7 进行中。已完成：M1 最小可用（I1–I14，含 native 部署）、M2 配置编辑（分组、订阅、规则集、通用设置 / 原始覆盖 / 预览、历史与回滚）、M3 运行时与工具（概览 / 连接 / 日志、代理 / 运行规则页、设置页并撤掉 zashboard、规则命中测试、出口地区探测与地区分组）、M4 看门狗（内核无响应检测、页面告警、经监管者重启）、备份导出 / 导入、内核版本列表、更新服务 `junction kernel-update`、更新编排（健康检查、自动切回、更新历史、设置页）、自动更新（每天检查、提醒、空闲时段执行）、看门狗自动重启、出口地区自动探测；M7 导出与公网访问；M5 macOS 桌面客户端 I2–I8 与本地打包（等本机实测）。待做：M5-I1 实测与发版 CI、M6；M8 docker 部署已完成 |
| 部署（镜像、s6、宿主机脚本） | native 已完成（I13）；docker 已完成（M8，不支持 TUN） |
| 实测（设计文档第 17 节 T1–T8） | 进行中（T1–T5、T8 已完成；T6 部分完成，T7 随 M6）；本地实测，随对应迭代进行（决策 D31） |

下一步：M5 桌面版本机实测（helper 安装、TUN、休眠唤醒、切网），确认是否在 CI 打 `.dmg`；之后 M6。开发顺序为先 native 部署，docker 放到最后（M8）。

---

## 2. 仓库结构（目标）

```
junction/
├── AGENTS.md                  # 设计与开发规范（必读）
├── docs/
│   ├── design.md              # 设计文档
│   ├── development.md         # 本文
│   └── decisions.md           # 决策记录
├── cmd/junction/main.go       # 管理服务入口：serve / init / healthcheck 子命令；helper（桌面版 root 守护进程）
├── internal/
│   ├── config/                # 环境变量、路径、监听地址（全部可配置）
│   ├── model/                 # 实体、快照、规范化哈希、条目差异
│   ├── store/                # SQLite：工作副本、版本、状态、设置；备份的导出、读取与整体替换
│   ├── check/                 # 保存时的结构检查（只拒绝新引入的错误）
│   ├── inline/                # 手动规则集：校验、计数、各内核翻译
│   ├── kernel/                # KernelAdapter 接口、能力声明
│   │   ├── mihomo/            # 渲染（含客户端模式）、校验、热加载、白名单、规则命中测试（连接表 + 内核日志）
│   │   └── singbox/           # 渲染、校验、SIGHUP 重载、节点转换、白名单（M6）
│   ├── controller/            # KernelController：systemd（D-Bus）、s6（s6-svc / s6-svstat）、helper（桌面版）、外部命令（测试与无监管者的环境）
│   ├── helper/                # 桌面版 root helper：unix socket 白名单操作、对端 uid 校验、内核监管、系统代理（networksetup）、安装 / 卸载
│   ├── watchdog/              # 内核无响应检测：定时探测内核 API，记录状态变化
│   ├── dialer/                # DirectDialer：Linux 直连；macOS 绑定物理网卡（M5）
│   ├── apply/                 # 应用流程编排、全局锁、步骤事件、超时重试
│   ├── subscription/          # 预检、暂存、UA、解析（复用 mihomo 代码）、节点数核对
│   ├── probe/                 # 出口地区探测、地区分组生成
│   ├── kernels/               # 已安装的内核版本：<根>/<内核>/<版本>/ + current 链接；版本比较
│   ├── release/               # 内核官方 GitHub Releases：版本、发布说明、本平台文件的下载地址和 sha256（缓存一小时）
│   ├── kernelupdate/          # 更新服务：下载、校验 sha256、安装到版本目录、用新版本校验配置、切换 current、写报告
│   ├── inbound/               # 入站：密钥生成、分享链接（D51）
│   ├── traffic/               # 分组流量：按连接读数差累计到链路上的每个分组、汇总（D50）
│   ├── export/                # 客户端模式导出、token、访问记录
│   ├── httpapi/               # /api 路由、登录会话、If-Match、错误格式
│   ├── kernelproxy/           # /kernel/* 白名单反代（含 WebSocket）
│   ├── publicsrv/             # 订阅端口：只有 /sub/:token、限流、封禁、可信代理
│   └── webui/                 # embed 前端构建产物
├── web/                       # 前端（Vite + Vue 3 + Element Plus）
├── desktop/                   # macOS 桌面版：Tauri 2 菜单栏壳（src-tauri/src：main 托盘与窗口、server 拉起管理服务、helper 安装、update 新版本提示）
├── deploy/
│   ├── common/
│   │   └── kernel-run         # 读 kernel.active 后 exec 对应内核（两种模式共用）
│   ├── docker/
│   │   ├── Dockerfile         # 多阶段：前端构建 → 交叉编译、下载校验内核和 s6-overlay → 运行镜像（只有 COPY）
│   │   ├── docker-compose.yml
│   │   └── rootfs/etc/s6-overlay/  # s6-rc 服务：init-config / kernel / manager / kernel-update
│   └── native/
│       ├── install.sh         # 一键安装 / 升级（下载发行包、校验、建用户、宿主机准备、装 unit）
│       ├── uninstall.sh       # 停服务、删程序和 unit、恢复 sysctl / resolved；数据默认保留
│       ├── systemd/           # junction-init / junction-kernel / junction 三个 unit
│       ├── polkit/50-junction.rules
│       ├── sudoers/junction   # 没有 polkit 时的退路
│       └── junction.env.example
└── test/
    ├── golden/                # 渲染快照（每个内核一套）
    └── e2e/                   # Playwright 端到端
```

> 当前已有：`cmd/junction`（`init`、`password`、`serve`、`version`）、`internal/config`、`internal/model`、`internal/store`、`internal/check`、`internal/mask`、`internal/kernel/mihomo`（渲染、校验、热加载客户端）、`internal/controller`（systemd、外部命令）、`internal/watchdog`、`internal/kernels`、`internal/release`、`internal/kernelupdate`、`internal/atomicfile`、`internal/apply`、`internal/httpapi`、`internal/inline`、`internal/subscription`、`internal/dialer`、`internal/probe`、`internal/kernelproxy`、`internal/webui`、`test/e2e`（harness、Playwright、冒烟用例）、`web/`、文档。

---

## 3. 技术栈与版本

| 部分 | 选型 | 版本要求 |
|---|---|---|
| 内核 | mihomo（默认）、sing-box 官方版 | 发行包内置默认版本（`deploy/kernels.lock`，当前 mihomo v1.19.34、sing-box 1.14.7；Linux amd64 的 mihomo 用 compatible 版，见决策 D32），运行中可在线更新；CI 集成测试使用默认版本 |
| 进程监管 | s6-overlay v3 | — |
| 管理服务 | Go | 1.26+（`modernc.org/sqlite` 要求）；**禁止 CGO**（需交叉编译 darwin） |
| 存储 | SQLite，`modernc.org/sqlite` | 无 CGO |
| YAML | `gopkg.in/yaml.v3`（Node API 保序、记录行号） | — |
| mihomo 代码复用 | `github.com/metacubex/mihomo` 的 `common/convert`、provider 解析、`adapter` | 与镜像内核同版本 |
| 前端 | Vue 3.5、Element Plus 2.x、Vite、TypeScript 5.9、vue-tsc 2.x | vue-tsc 3 在当前组合下会误报，固定用 2.x |
| 前端依赖 | vue-router、codemirror 6、sortablejs、diff、yaml、qrcode | — |
| 端到端测试 | Playwright | — |

---

## 4. 后端关键接口

```go
// internal/kernel
type KernelAdapter interface {
    Name() KernelName // "mihomo" | "singbox"
    Capabilities() Capabilities
    // 渲染：返回配置字节、行号映射、当前内核不支持的条目
    Render(s *model.Snapshot, opt RenderOptions) (RenderResult, error)
    // 校验：调用内核二进制（mihomo -t / sing-box check），错误翻译为带条目 ID 的 ValidationError
    Validate(ctx context.Context, path string, lines []LineRef) []model.ValidationError
    // 应用：mihomo 走 PUT /configs；sing-box 调 KernelController.Reload
    Apply(ctx context.Context, path string) error
    // /kernel/* 反代白名单
    RuntimeWhitelist() []Route
    // 订阅内容 → 本内核节点（sing-box 需要；mihomo 只用于预检计数）
    ConvertNodes(raw []byte) ([]Node, []Issue)
}

type RenderOptions struct {
    Mask   bool           // 打码订阅地址和 secret（预览 / 历史）
    Client *ClientProfile // 非空表示导出给客户端（只对 mihomo 有效）
    Nodes  func(subID string) []Node // sing-box 展开节点用
}

type Capabilities struct {
    Providers, HotReload, GroupFilter bool
    GroupTypes                        []string
    RuleSetFormats                    []string
    Runtime                           struct{ Providers, GeoUpdate, DNSQuery bool }
}

// 规则命中测试是可选能力（kernel.Matcher）：业务代码做类型断言，不支持的内核页面上置灰
type Matcher interface {
    // 经内核的代理端口对 target 发起一次连接，返回内核匹配的规则和出口链路，然后断开
    RuleMatch(ctx context.Context, target string, proxyPort int, dial Dial) (RuleMatch, error)
    MatchesRule(m RuleMatch, r model.Rule) bool
}

// 出口地区探测是可选能力（kernel.NodeDialer）：适配器给出订阅里每个节点的拨号函数（经节点自己拨号，不经过内核），
// 探测逻辑在 internal/probe 里与内核无关
type NodeDialer interface {
    NodeDialers(ctx context.Context, s model.Snapshot, subID string) (map[string]Dial, error)
}

// internal/controller
type KernelController interface {
    Status(ctx context.Context) (Status, error) // 监管者眼里的内核服务：ActiveState / SubState / MainPID / Restarts
    Reload(ctx context.Context) error            // mihomo 用热加载，不调这里；sing-box 用它发 HUP
    Restart(ctx context.Context) error           // 内核不响应时经监管者重启（网页上的“重启内核”）
}
// 实现：*Systemd（D-Bus，权限不够时退回 sudoers 放行的 systemctl）、*Command（执行外部命令，
// 给测试和不使用 systemd 的环境；`<命令> status` 打印“ActiveState SubState”，不支持就当作没有状态）。
// *S6（s6-svc / s6-svstat，docker 模式，见 8.2）。junction serve 按 CONTROLLER 选实现。

// internal/watchdog
type State struct {
    Running  bool     // 连续失败达到阈值（默认 2 次）才变为 false
    Version  string   // 探测成功时读到的内核版本
    Since    int64    // 最近一次在“正常 / 有失败”之间变化的时间（毫秒）
    Failures int
    LastErr  string
    Service  *Service // 没有响应时内核服务的状态，读不到为 nil
}
func New(probe func(ctx) (string, error)) *Watchdog
func (w *Watchdog) Start(ctx)            // 立即探测一次，然后按间隔（默认 5 秒）在后台继续
func (w *Watchdog) Check(ctx) State      // 立即探测一次（页面上的“重试”）

// 无响应时自动重启（决策 D42）：策略存 settings 表 watchdog_policy；httpapi.Server.StartAutoRestart 每 5 秒看一次结论
type RestartPolicy struct { Enabled bool; AfterSeconds, MinIntervalMinutes int } // 默认关、60 秒、10 分钟
func (a *AutoRestart) Consider(ctx, st State) bool // 只在服务状态 active 时、无响应够久、过了最短间隔、拿到“控制内核”的锁（与内核更新共用）时重启

// internal/dialer
type DirectDialer interface {
    // 订阅直连预检、出口探测都必须经它发出，保证绕开 TUN
    DialContext(ctx context.Context, network, addr string) (net.Conn, error)
}

// internal/apply
type Step string // render | validate | write-cache | write | reload | record
type Event struct {
    Step   Step
    Done   bool
    Errors []model.ValidationError
    Notice *Notice // 订阅节点数核对、sing-box 重载提示等
}
func (a *Applier) Apply(ctx context.Context, message string, emit func(Event)) (*model.Revision, error)
// 用给定的快照替换内核正在运行的配置，不记录版本（导入备份后切到备份里已应用的版本）：
// prev 是内核此刻真正在运行的快照，staged 是事先拉取好的订阅内容，before 在应用的锁里、动任何东西之前执行
func (a *Applier) Load(ctx, snap, prev model.Snapshot, hasPrev bool, staged map[string]store.Staged, emit func(Event), before func() error) error
func (a *Applier) ValidateSnapshot(ctx, snap model.Snapshot) ([]model.ValidationError, error) // 只渲染并校验一份给定的快照

// internal/store：备份是一份数据库内容的副本
type Backup struct { Working; Revisions; State; HasState; Settings; Staged }
func (s *Store) Export(ctx) (path string, err error)          // 一致的备份文件，不含本机的密码和内核 secret
func ReadBackup(ctx, path) (Backup, error)                    // 旧版本自动迁移；不是备份 / 来自更新版本时返回 ErrNotBackup / ErrNewerBackup
func (s *Store) Dump(ctx) (Backup, error)                     // 当前数据库的内容（导入失败时恢复用）
func (s *Store) Replace(ctx, b Backup, keep ...string) error  // 一个事务里整体替换；keep 里的设置项保留本机的值

// internal/kernels：已安装的内核版本。目录布局 <根>/<内核目录>/<版本>/<二进制>，current 是相对符号链接
type Dir struct{ Root string }
func (d Dir) List(k kernel.Name) ([]Info, error)   // 新的在前；只认真正的目录，不跟符号链接
func (d Dir) Current(k kernel.Name) string         // current 指向的版本
func (d Dir) Installed(k kernel.Name, tag string) bool
func Compare(a, b string) int                     // 语义化版本的先后，忽略开头的 v
func ValidVersion(v string) bool                  // 能不能当版本目录名

// internal/release：一个内核的官方发布源
src := release.New(kernel.Mihomo, apiBase, downloadBase)
src.Platform = release.DefaultPlatform()
src.List(ctx, count, prerelease, refresh) ([]Release, error) // 结果在内存里缓存一小时
src.ByTag(ctx, tag) (Release, error)
type Release struct { Tag; Prerelease; PublishedAt; Notes; Asset *Asset } // Asset：本平台文件的下载地址和 sha256

// internal/kernelupdate：更新服务（root 运行：junction kernel-update <内核>-<版本>[-direct|proxy]）
func Parse(instance string) (Request, error)            // 只接受这一种参数形式
func Run(ctx, req Request, env Env) Result              // 下载 → 校验 → 安装 → 用新版本校验配置 → 切换 current；失败不碰 current
func WriteReport(reportDir, instance string, res Result) error
func ReadReport(reportDir, instance string, since time.Time) (Result, bool, error) // 结束时间早于 since 的是旧报告

// 管理服务这一侧的编排：更新服务 → 重启内核 → 健康检查 → 不正常时切回原来的版本 → 记更新历史
type Updater struct { Controller; Kernels kernels.Dir; ReportDir string; History; Health func(ctx, k, want) error }
func (u *Updater) Update(ctx, k kernel.Name, tag string, viaProxy, running bool, emit func(Event)) Outcome
// running 为 false（这个内核没在运行）时只安装不重启；Outcome.Result 即历史里的结果

// internal/autoupdate：自动更新的策略和调度（外部能力都注入，httpapi.Server.StartAutoUpdate 组装）
type Policy struct { Notify, Auto bool; WindowStart, WindowEnd string; MaxConnections int; ViaProxy bool }
func (p Policy) InWindow(t time.Time) bool          // 结束早于开始表示跨午夜
type Scheduler struct { Policy; Latest; Connections; Failed; Update; Now }
func (s *Scheduler) Tick(ctx)                       // 该检查就检查（每天一次，失败一小时后重试）；开了自动更新、在时段内、连接少、这个版本没失败过就更新
func (s *Scheduler) Kick(ctx) / Recheck()           // 保存策略后立即跑一轮 / 手动更新后重新检查

// KernelController.Update(ctx, instance)：启动更新服务并等它结束
//   Systemd：启动 junction-kernel-update@<实例>.service（D-Bus 的任务在 oneshot 进程退出时才结束），权限不够时退回 sudoers
//   Command：执行 <命令> update <实例>
```

**实现要点**

- 渲染 mihomo 时用 yaml.v3 Node 构建，记录每个规则 / 分组 / 订阅 / 规则集所在行，供 `-t` 错误回填到条目。
- 原始覆盖深度合并：对象递归合并，数组整体替换；合并前检查越界键。
- 应用全程持有全局互斥锁；读快照在同一个只读事务里完成。
- 写配置文件一律“写临时文件 + fsync + rename”。
- 所有涉及订阅地址的日志和 API 输出经统一的打码函数。

---

## 5. 数据库表结构（SQLite）

```sql
-- 工作副本：整份快照存一行 JSON，规模小、读写简单、天然支持哈希和回滚
CREATE TABLE working (
  id            INTEGER PRIMARY KEY CHECK (id = 1),
  snapshot_json TEXT    NOT NULL,
  version       INTEGER NOT NULL           -- workingVersion，乐观锁
);

CREATE TABLE revisions (
  id              INTEGER PRIMARY KEY,
  created_at      INTEGER NOT NULL,
  message         TEXT    NOT NULL,
  snapshot_json   TEXT    NOT NULL,
  snapshot_hash   TEXT    NOT NULL,
  kernel          TEXT    NOT NULL,        -- 应用时的内核
  rendered_config TEXT    NOT NULL         -- 下发给内核的配置（含真实地址，只在服务端使用）
);

CREATE TABLE state (
  id                  INTEGER PRIMARY KEY CHECK (id = 1),
  applied_revision_id INTEGER NOT NULL REFERENCES revisions(id),
  auto_apply          INTEGER NOT NULL DEFAULT 0,
  kernel_active       TEXT    NOT NULL DEFAULT 'mihomo'
);

-- 订阅预检暂存（迁移 003；应用时写入 provider 缓存，丢弃时删除）
CREATE TABLE staged_subscriptions (
  subscription_id TEXT PRIMARY KEY,
  url             TEXT    NOT NULL,
  content         BLOB    NOT NULL,
  filtered_count  INTEGER NOT NULL,
  fetched_at      INTEGER NOT NULL
);

CREATE TABLE export_links (
  id                 TEXT PRIMARY KEY,
  name               TEXT    NOT NULL,
  token_hash         TEXT    NOT NULL UNIQUE,  -- 只存哈希；明文只在创建 / 重置时返回一次并加密存储供页面展示
  token_enc          BLOB    NOT NULL,
  include_tun        INTEGER NOT NULL DEFAULT 0,
  allow_public       INTEGER NOT NULL DEFAULT 0,
  created_at         INTEGER NOT NULL,
  last_fetched_at    INTEGER,
  fetch_count        INTEGER NOT NULL DEFAULT 0,
  public_fetch_count INTEGER NOT NULL DEFAULT 0,
  last_ip            TEXT,
  last_source        TEXT,                     -- lan | public
  via_inbound        TEXT NOT NULL DEFAULT '', -- 经家里哪个入站上网（D58，迁移 008）
  rules              TEXT NOT NULL DEFAULT '[]', -- 额外规则 JSON（D59，迁移 009）
  match_target       TEXT NOT NULL DEFAULT '', -- 兜底 MATCH 目标，空表示沿用主规则
  with_nodes         INTEGER NOT NULL DEFAULT 0, -- 经家里时同时带上订阅节点（D60，迁移 010）
  own_rules          INTEGER NOT NULL DEFAULT 0  -- 独立规则：不带主规则（D61，迁移 011）
);

CREATE TABLE settings (                       -- 公网访问、管理密码哈希、内核 secret、入站对外地址等键值
  key   TEXT PRIMARY KEY,
  value TEXT NOT NULL
);

CREATE TABLE kernel_updates (                 -- 内核更新历史
  id           INTEGER PRIMARY KEY,
  created_at   INTEGER NOT NULL,
  kernel       TEXT    NOT NULL,
  from_version TEXT    NOT NULL,              -- 更新前 current 指向的版本
  to_version   TEXT    NOT NULL,
  result       TEXT    NOT NULL,              -- updated | rolled_back | failed | installed
  message      TEXT    NOT NULL,
  duration_ms  INTEGER NOT NULL,
  source       TEXT    NOT NULL DEFAULT 'manual' -- manual | auto（迁移 005）
);

CREATE TABLE ban_list (                       -- 订阅端口的临时封禁
  ip         TEXT PRIMARY KEY,
  until      INTEGER NOT NULL,
  fail_count INTEGER NOT NULL
);

CREATE TABLE group_traffic (                  -- 分组流量（D50，迁移 007）：按天、按分组累计，保留 90 天
  day       TEXT    NOT NULL,                 -- 2026-12-05（服务器时区）
  group_key TEXT    NOT NULL,                 -- 分组 ID；name:<名称>（内核自带分组）、_none（未经分组）、_total（合计）
  name      TEXT    NOT NULL,                 -- 最后一次记下的名称
  upload    INTEGER NOT NULL,
  download  INTEGER NOT NULL,
  PRIMARY KEY (day, group_key)
);
```

- 工作副本以整份 JSON 存储，结构定义以 Go 的 `model.Snapshot` 为准（与前端 `web/src/types.ts` 保持一致）。
- 数据库文件权限 600。备份用 `GET /api/backup`（`Store.Export`：`VACUUM INTO` 生成一致快照，去掉本机的密码和内核 secret 后再压缩一遍，不留痕迹）；直接拷贝文件会带上这两项，也拿不到 WAL 里还没合并的内容。
- schema 变更用递增的迁移脚本（`internal/store/migrations/NNN_xxx.sql`），启动时自动执行。

---

## 6. API 约定

- 所有接口 JSON；前缀 `/api`；登录后用 HttpOnly 会话 Cookie（`junction_session`，30 天，只存在内存里，管理服务重启后需重新登录）。
- 管理密码以 bcrypt 存在 `settings` 表（`admin_password_hash`），由服务器上的 `junction password` 设置（终端上输入两次，或从标准输入读一行，安装脚本用后者）；未设置时登录接口提示运行该命令。
- `junction init`（native 由 `junction-init.service` 执行）：建 `DATA_DIR/mihomo`、写 `kernel.active`（默认 mihomo）、生成内核 secret（`settings.kernel_secret`）、写初始工作副本（决策 D34），渲染并用 `mihomo -t` 校验后写配置、记为版本 #1；之后每次执行：配置文件丢失则按已应用版本重写，内容不一致只提示不覆盖（应用一次即可恢复）。可重复执行。
- 返回给页面的快照一律经打码（订阅地址）；工作副本尚未初始化时接口返回 503 `not_initialized`。
- 修改工作副本的接口必须带 `If-Match: <workingVersion>`，响应返回新的 `workingVersion`。
- 错误格式：

```json
{ "code": "conflict", "message": "配置已在其他页面被修改，请刷新后再保存", "errors": [ { "entity": "rule", "id": "rule_x", "line": 173, "message": "..." } ] }
```

| HTTP | code | 场景 |
|---|---|---|
| 401 | unauthorized | 未登录 |
| 403 | forbidden | `/kernel/*` 白名单外 |
| 404 | not_found | 资源不存在；订阅端口上的任何非法请求 |
| 409 | conflict | `If-Match` 版本不一致 |
| 422 | invalid | 结构检查失败、预检未通过、引用中不能删除 |
| 423 | locked | 正在应用中；正在更新内核 |
| 503 | not_initialized | 工作副本尚未初始化（未运行 `junction init`） |
| 429 | rate_limited | 订阅端口限流（封禁期间统一返回 404） |

- **应用进度**：`POST /api/apply` 返回 `text/event-stream`，逐步推送 `Event`，最后一条包含结果（版本号、错误或提示）。前端 `ApplyDialog` 按事件更新步骤。内核更新（`POST /api/kernel/update`、`/rollback`）同样是事件流，前端 `KernelUpdateDialog` 显示步骤和结果。
- 接口清单见设计文档附录 A。前端 `web/src/api/index.ts` 的函数签名就是接口契约，正式实现时保持函数签名不变，只替换内部实现。

---

## 7. 前端

### 7.1 结构（`web/src`）

| 目录 / 文件 | 说明 |
|---|---|
| `api/http.ts` | fetch 封装：错误转 `ApiError`、401 跳登录页、SSE 解析 |
| `api/server.ts` | 已接入管理服务的接口（登录、状态、工作副本、规则、丢弃、应用） |
| `api/index.ts` | 尚未接入的页面仍在用的演示实现；页面接入后把对应函数移到 `server.ts` |
| `api/runtime.ts` | 运行时接口（当前用定时器模拟 WebSocket） |
| `mock/` | demo 专用：`db.ts`（localStorage）、`seed.ts`（演示数据）、`render.ts`（双内核渲染、校验、差异）、`inline.ts`（手动规则集）、`match.ts`（命中模拟）。正式开发后删除，`render.ts` / `inline.ts` 的逻辑迁移到 Go |
| `stores/config.ts` | 全局状态：工作副本、版本、未应用修改、应用弹窗、错误高亮、当前内核、主题 |
| `components/` | 布局、状态栏、应用弹窗、差异列表、Logo、YAML 编辑器、流量图、目标选择 / 标签 |
| `views/` | 每个页面一个文件 |
| `types.ts` | 实体类型，与后端 `model.Snapshot` 保持一致 |
| `styles.css` | 全局样式与主色变量（`--el-color-primary*`） |

表格在手机宽度（≤ 768px）下的次要列用 `v-if="!isMobile"` 不渲染，不要只用样式隐藏：表格的列宽表不会跟着变，后面的列会整体错位。

对话框和抽屉的宽度全局限制在屏幕宽度以内（`styles.css`），新页面的对话框照常写固定宽度即可；手机上不要假设“值留空也能保存”这类行为，用例里填上必填项。

### 7.2 demo 转正式

1. `api/index.ts`、`api/runtime.ts` 的函数改为调用真实接口，签名不变；运行时数据改为经 `/kernel/*` 的 WebSocket。
2. 删除 `mock/`，渲染预览改用 `GET /api/preview`，校验错误来自后端。
3. 规则命中测试、出口探测、公网可达检测改为真实接口。
4. 登录改为会话 Cookie；接口基础地址由运行环境注入（桌面端需要）。

### 7.3 本地运行

前端需要后端。最省事的方式是启动端到端环境（假服务器 + 真实 mihomo + 真实 junction，数据在临时目录）：

```bash
make build                                       # 构建前端并编译 .cache/junction
MIHOMO_BIN=$PWD/.cache/kernels/mihomo JUNCTION_BIN=$PWD/.cache/junction \
  E2E_PORT=8080 go run ./test/e2e/harness/cmd/e2e-env   # http://127.0.0.1:8080，密码 e2e-password
cd web && npm run dev                            # http://127.0.0.1:5173，/api 转发到 JUNCTION_API（默认 127.0.0.1:8080）
npm run typecheck
```

已接入的页面：规则、分组、订阅、规则集、历史、高级（M1–M2）；概览、连接、日志、代理、运行规则、设置（M3）；导出（M7-I1，公网访问设置在 M7-I3 启用）。全部配置与运行页面均已接入，`Pending.vue` 占位已移除。

---

## 8. 构建与部署

两种部署模式（docker / native）使用同一个 `junction` 二进制和同一套数据目录结构，差别只在监管者和 `KernelController` 的实现。管理服务启动时由 `CONTROLLER` 环境变量选择实现（`s6` / `systemd`），不做自动探测。

### 8.1 镜像（`deploy/docker/Dockerfile`）

在仓库根目录构建：`docker build -f deploy/docker/Dockerfile .`（`--build-arg VERSION=` 写进版本号）。前两个阶段跑在构建平台上（交叉编译），运行阶段只有 COPY，多架构构建不需要 QEMU。

1. **web 阶段**：`node:22`，`npm ci && npx vite build`。
2. **build 阶段**：`golang`，拷贝前端产物到 `internal/webui/dist`，按 `TARGETARCH` 交叉编译 `junction`；`scripts/fetch-kernels.sh` 下载并校验默认版本的 mihomo、sing-box，放到 `/opt/junction/kernels/<内核>/<版本>/`；下载 s6-overlay（版本和 sha256 写在 Dockerfile 里）；带上 CA 证书和时区数据。
3. **运行阶段**：`alpine` + 上面的产物 + `deploy/docker/rootfs`。不建用户，管理服务以数字 uid/gid 10010 运行。环境变量的镜像默认值见 8.5（`CONTROLLER=s6`、`TUN_SUPPORTED=false` 等）；`S6_KEEP_ENV=1` 让各服务看到容器环境变量，`S6_BEHAVIOUR_IF_STAGE2_FAILS=2` 让初始化失败时容器退出。

### 8.2 s6 服务（`deploy/docker/rootfs/etc/s6-overlay/`，决策 D48）

| 服务 | 类型 | 内容 |
|---|---|---|
| `init-config` | oneshot，root（`scripts/init-config`） | 把数据目录属主改为 10010（`/data/kernels` 除外）；`/data/kernels/<内核>/current` 不存在时放入镜像自带的版本；`/data/kernels` 改回 root、去掉组和其他人的写权限；建报告目录；`s6-svperms -G :10010` 开放 `kernel`、`kernel-update` 的控制权；建属 10010 的请求目录 `kernel-update/request`；有 `JUNCTION_ADMIN_PASSWORD` 时设密码；最后以 10010 执行 `junction init` |
| `kernel` | longrun，root | 执行 `kernel-run`；finish 脚本把异常退出（退出码非 0，或被 SIGTERM 以外的信号杀死）的次数写进服务目录的 `restarts` |
| `manager` | longrun，`s6-applyuidgid -u 10010 -g 10010 -G 10010` | `junction serve`；依赖 `init-config` |
| `kernel-update` | longrun，root，不在 user bundle 里 | 读取并删除 `request/instance`，只接受 `[A-Za-z0-9._-]`，执行 `junction kernel-update <实例>` |

`KernelController` 的 s6 实现（`internal/controller/s6.go`）：`Reload` = `s6-svc -h`；`Restart` = 内核在运行时 `s6-svc -r`，否则 `s6-svc -u`，并像 systemd 一样等新进程起来才返回（最多 60 秒）；`Status` 读 `s6-svstat -o up,wantedup,pid,exitcode,signum` 和 `restarts`；`Update` 写请求文件 → `s6-svc -o kernel-update` → 等请求被取走、服务停下（30 秒没取走或超时则 `s6-svc -d`），结果读报告。

### 8.3 native 模式

**发行包**：CI 为 linux/amd64、linux/arm64、linux/armv7 构建 `junction-<版本>-linux-<架构>.tar.gz`，内含 `junction`、默认版本（`deploy/kernels.lock`）的 mihomo 和 sing-box、`deploy/common` 与 `deploy/native` 下的文件，以及 `SHA256SUMS`，发布到 GitHub Releases。

**安装位置**

| 内容 | 位置 |
|---|---|
| 管理服务 | `/usr/local/bin/junction` |
| 内核与启动脚本 | `/usr/local/lib/junction/kernel-run`；内核 `/usr/local/lib/junction/kernels/<内核>/<版本>/`，`kernels/<内核>/current` 链接指向当前版本（root 所有，管理服务只读） |
| 环境变量 | `/etc/junction/junction.env`（权限 640，属组 junction） |
| 数据 | `/var/lib/junction`（属主 junction，权限 700） |
| unit | `/etc/systemd/system/junction{,-init,-kernel}.service` |
| 授权 | `/etc/polkit-1/rules.d/50-junction.rules`，或 `/etc/sudoers.d/junction` |
| 安装记录 | `/var/lib/junction/.install-state`（安装前的 sysctl / resolved 原值，卸载时恢复） |

**systemd unit 要点**

- `junction-init.service`：`Type=oneshot`、`RemainAfterExit=yes`、`User=junction`，执行 `junction init`。
- `junction-kernel.service`：`User=root`、`Requires=junction-init.service`、`After=junction-init.service network-online.target`、`Restart=always`；`ExecStart=/usr/local/lib/junction/kernel-run`；`ExecReload=/bin/kill -HUP $MAINPID`。**不依赖** `junction.service`。
- `junction-kernel-update@.service`：`Type=oneshot`、`User=root`、`EnvironmentFile=-/etc/junction/junction.env`、`TimeoutStartSec=900`，`ExecStart=/usr/local/bin/junction kernel-update %i`；参数严格校验（内核名白名单、版本号格式、下载方式白名单），来源固定为官方仓库。`ProtectSystem=strict` 下只能写 `/usr/local/lib/junction/kernels`、`/var/lib/junction/mihomo`、`/var/lib/junction/singbox`（用新版本校验配置时可能要下载 geo 数据库；这三个目录必须事先存在，由安装脚本和 `junction init` 建好，**不能带 `-` 前缀**——systemd 在加载单元时就把它忽略掉了，测试机上实测）；报告目录 `RuntimeDirectory=junction/update`（`Preserve=yes`，root 所有、所有人可读）。改过 `DATA_DIR` 或 `KERNELS_DIR` 的要同步改这个 unit 的 `ReadWritePaths`（和 `junction.service` 一样）。
- `junction.service`：`User=junction`、`After=junction-init.service`、`Restart=always`、`EnvironmentFile=/etc/junction/junction.env`；加固项 `NoNewPrivileges=yes`、`ProtectSystem=strict`、`ReadWritePaths=/var/lib/junction`、`ProtectHome=yes`、`PrivateTmp=yes`。

**polkit 规则**：只放行 `subject.user == "junction"` 对 `unit == "junction-kernel.service"` 的 `org.freedesktop.systemd1.manage-units`（`verb` 限于 `start` / `stop` / `restart` / `reload`），以及对 `junction-kernel-update@<实例>.service` 的 `start`（实例只允许字母、数字、点、横线、下划线；参数是否合法由 `junction kernel-update` 自己校验）。管理服务通过 systemd D-Bus（`ReloadUnit` / `RestartUnit` / `StartUnit`）调用，不执行 shell。sudoers 退路多放行一条 `systemctl start junction-kernel-update@*`。

**安装 / 升级**：`sudo install.sh --lan-ip <地址> [--port 8080] [--version vX | --package 本地发行包] [--auth auto|polkit|sudoers]`。首次安装在终端上输入管理密码（非交互用环境变量 `JUNCTION_ADMIN_PASSWORD`）；数据库已存在（升级、或卸载时保留了数据）时沿用原密码。已安装时再次运行即为升级：只替换程序并重启管理服务，**不重启内核**；发行包自带的内核版本只在 `kernels/<内核>/current` 不存在时设为当前版本，之后由网页在线更新切换（M4），升级程序不会降级内核。不要 `restart junction-init`：内核 unit `Requires` 它，会连带重启内核。

**卸载**：`sudo uninstall.sh [--purge]`：停止并删除服务、程序、授权规则；按 `.install-state` 恢复 `ip_forward` 和 resolved（删除 stub 关闭配置、恢复 `/etc/resolv.conf` 链接）；默认保留数据、配置和用户，`--purge` 一并删除。

**打包**：`make web && scripts/package.sh <amd64|arm64|armv7> <版本> <输出目录>`（发版流程和系统级测试共用）。

**macOS 桌面版**（M5，决策 D53、D54）：`make web && scripts/package-desktop.sh <arm64|amd64> <版本> <输出目录>`，只能在 Mac 上运行（需要 Rust 和 Node），产出 ad-hoc 签名的 `junction-<版本>-macos-<架构>.dmg`；版本号打包时经 `tauri build --config` 注入，仓库里保持 `0.0.0`。App 内带 `bin/junction`（内嵌前端）和固定版本的 `bin/mihomo`。目前只在本地打包，CI 尚未接入。

| 位置 | 内容 |
|---|---|
| `~/Library/Application Support/Junction/` | 用户数据目录（数据库、内核配置、订阅缓存、`junction.log`），结构与 native 相同 |
| `/Library/PrivilegedHelperTools/com.jinglu99.junction.helper` | helper（`junction` 的副本，root 所有） |
| `/Library/LaunchDaemons/com.jinglu99.junction.helper.plist` | launchd 守护进程定义 |
| `/Library/Application Support/Junction/` | root 所有：内核副本、内核运行目录 `mihomo/`（配置副本、`cache.db`、geo 数据库）、helper 状态与 `helper.log` |
| `/var/run/com.jinglu99.junction.helper.sock` | helper 的 socket，只接受安装时登记的 uid 和 root |

启动流程：壳运行 `junction init` → 比对 helper 报告的 sha256 与 App 内二进制，不一致就经 `osascript` 管理员授权执行 `junction helper install` → 拉起 `junction serve`（`127.0.0.1` 随机端口、随机 token）→ 窗口打开 `/api/desktop/session?token=…` 换会话。管理服务异常退出时壳重新拉起（一分钟内超过 5 次放弃并直接让 helper 关代理）；壳消失时管理服务两秒内自行退出，内核和系统代理不受影响。

### 8.4 分支与发布

- 分支模型见 `AGENTS.md` 第 8 节：开发分支 → `pre-release`（用户测试）→ 用户手动合入 `main`。
- CI（`.github/workflows/ci.yml`）在所有分支和 PR 上运行；只改了 `docs/` 和 Markdown 文件的推送不触发（不检查、不发包）。

**自动发版**（决策 D37）：推送到 `pre-release`、`main` 或推送 `v*` 标签时，全部检查通过后接着算版本号、打包、发布。

| 触发 | 版本号 | 发布 |
|---|---|---|
| 推送 `pre-release` | 上一个正式版小版本 +1，再加 `-rc.<序号>`（序号 = 该版本号下已有的最大序号 + 1），如 `v0.2.0-rc.1` | 预发布版，不影响“最新版” |
| 推送 `main` | 上一个正式版小版本 +1，如 `v0.2.0` | 正式版；发布后把 `pre-release` 快进到这次发布的提交，`pre-release` 上已有新提交时改为把该提交合并回去 |
| 推送 `v*` 标签 | 标签名 | 版本号带 `-` 的发为预发布版 |

**docker 镜像**（决策 D44，M8 实现）：推送 `pre-release` / `main` 发布时，同时构建多架构镜像（amd64 / arm64 / armv7）推送到 `ghcr.io/jinglu99/junction`，标签为这次的版本号，外加 `pre-release` 或 `latest`。镜像是私有的，拉取前要先用带 `read:packages` 权限的 classic token 执行 `docker login ghcr.io`。

- 版本号规则在 `scripts/next-version.sh`，更新 `pre-release` 在 `scripts/sync-pre-release.sh`，各带单元测试。当前提交已有对应标签时沿用（重跑不跳号），已经发布过的版本不重复发；`pre-release` 的最新提交本身是一个正式版时不打包。
- 手动触发：填版本号则按它打包；留空按分支规则计算（其他分支按 `pre-release` 的规则）；默认只构建不发布，产物在本次运行里下载。
- 测试机装测试包：`sudo install.sh --version v0.2.0-rc.3`；不带版本装的是最新正式版。

### 8.5 环境变量

| 变量 | docker 默认 | native 默认 | 说明 |
|---|---|---|---|
| `LISTEN_ADDR` | 必填 | 必填（安装时填写） | 管理端口，只绑局域网地址 |
| `PUBLIC_LISTEN_ADDR` | 空 | 空 | 订阅端口监听地址；设了就固定用它、始终监听，页面只读；空则按页面「公网访问」的设置启停（D45） |
| `KERNEL_API` | `http://127.0.0.1:9090` | 同左 | 内核 Clash 兼容 API |
| `DATA_DIR` | `/data` | `/var/lib/junction` | 数据根目录 |
| `CONTROLLER` | `s6` | `systemd` | `KernelController` 实现：`systemd`、`s6`、`command` |
| `S6_SERVICE_DIR` | `/run/service` | — | `CONTROLLER=s6` 时 s6 的服务目录（内含 `kernel`、`kernel-update`） |
| `TUN_SUPPORTED` | `false` | `true` | 部署方式能否建 TUN；为 false 时应用开着 TUN 的配置校验失败、初始 DNS 只监听 `127.0.0.1:1053`（D43、D48） |
| `JUNCTION_ADMIN_PASSWORD` | 可选 | 安装脚本用 | docker：设置时每次启动按它重设管理密码 |
| `TZ` | compose 里设置 | 系统时区 | 自动更新空闲时段的时区 |
| `KERNEL_UNIT` | — | `junction-kernel.service` | systemd 模式下内核的 unit 名 |
| `KERNEL_CONTROL_CMD` | — | — | `CONTROLLER=command` 时必填：控制内核的命令（绝对路径），管理服务以 `reload` 或 `restart` 为唯一参数调用它，不带 shell。给测试和不使用 systemd 的环境用 |
| `MIHOMO_BIN` / `SINGBOX_BIN` | `/data/kernels/<内核>/current/...` | `/usr/local/lib/junction/...` | 校验用二进制 |
| `PROBE_URL` | `https://ipinfo.io/json` | 同左 | 出口地区探测地址（http(s)） |
| `KERNELS_DIR` | `/data/kernels` | `/usr/local/lib/junction/kernels` | 已安装内核版本的目录（root 所有，管理服务只读） |
| `RELEASE_API_BASE` | `https://api.github.com` | 同左 | 内核官方发布信息的接口前缀（测试和镜像可以改） |
| `RELEASE_DOWNLOAD_BASE` | `https://github.com` | 同左 | 内核发布文件的下载前缀 |
| `GITHUB_TOKEN` | 空 | 空 | 可选：提高 GitHub 接口的调用额度（未登录时每个 IP 每小时 60 次） |
| `UPDATE_PROXY` | `http://127.0.0.1:7890` | 同左 | 更新服务“经代理下载”时用的代理地址（内核的代理端口）；改过代理端口要跟着改 |
| `UPDATE_REPORT_DIR` | `/run/junction/update` | 同左 | 更新服务写结果报告的目录（管理服务读；unit 用 `RuntimeDirectory` 建它，改这里要同步改 unit） |
| `DESKTOP` | — | — | 桌面版（壳设为 `true`）：用 token 代替密码登录、不开订阅端口、页面隐藏旁路由专属功能；与 `CONTROLLER` 无关，端到端测试用它配 `command` 控制器 |
| `DESKTOP_TOKEN` | — | — | `DESKTOP=true` 时必填（≥ 32 字符）：`Authorization: Bearer` 或换会话用的 token，壳每次启动随机生成 |
| `HELPER_SOCKET` | — | — | `CONTROLLER=helper` 时 helper 的 socket，默认 `/var/run/com.jinglu99.junction.helper.sock`；`CONTROLLER=helper` 时直连改为绑定物理网卡、渲染不写 Linux 专属 TUN 项 |

### 8.6 宿主机准备

native 模式需要：`net.ipv4.ip_forward=1`；关闭 systemd-resolved stub 监听；数据目录属主为服务用户；检查 nftables 和 `/dev/net/tun`。由 `install.sh` 完成并记录原值以便卸载恢复。docker 模式不建 TUN（D43），不改宿主机设置，数据目录属主由容器的 `init-config` 处理（D48）。

**exclude-uid**：管理服务渲染配置时自动把自身运行的 uid（`os.Getuid()`）加入 TUN 的 `exclude-uid`，两种模式都不需要手动配置。

---

## 9. 测试策略

| 层次 | 内容 | 工具 |
|---|---|---|
| 单元测试（后端） | 结构检查、手动规则集解析与翻译、深度合并、哈希、差异、打码、token 与限流、应用流程（假内核）、API（`httptest`） | `go test -race`；核心包覆盖率 ≥ 80% |
| 单元测试（前端） | 接口层数据转换、状态管理（保存、409 处理、自动应用）、工具函数、手动规则集解析 | Vitest |
| 渲染快照 | 一组固定快照分别渲染为 mihomo / sing-box / 客户端模式，与 `test/golden/` 比对 | `go test` + golden 文件 |
| 内核校验 | golden 渲染结果交给真实的 `mihomo -t`、`sing-box check` | CI 中用 `scripts/fetch-kernels.sh` 下载默认版本 |
| 集成测试 | 直接启动真实 mihomo 二进制（不开 TUN、临时数据目录），跑应用、回滚、订阅预检、白名单、订阅端口隔离；不依赖 docker | `go test -tags integration` |
| 部署测试 | native：在 Debian 12 / Ubuntu 24.04 虚拟机（amd64）和 arm64 设备上安装、升级、卸载；验证 polkit 权限边界和 sudoers 退路。docker：`test/system/docker.sh`（CI），含 docker ↔ native 数据目录迁移 | 虚拟机 + 脚本；docker 在 CI |
| 端到端 | 页面级、接口与流量级、系统级三层，见 9.3 | Playwright、`go test -tags e2e`、系统脚本 |
| 验收 | 设计文档第 19 节清单，在本地（Linux 虚拟机或容器）执行；目标小主机上复验可选 | — |

**改动前端后的最低验证**：`npm run typecheck`、`npm run test` 通过；相关页面用 Playwright 截图检查，没有控制台错误。

**按平台或架构分文件的代码要交叉编译一遍**：测试都跑在 amd64（本机是 arm64）上，`GOARCH=arm` 专属的文件只有在交叉编译时才会被编译。发行包的三个架构是 `GOOS=linux GOARCH=amd64`、`GOARCH=arm64`、`GOARCH=arm GOARM=7`，改了这类文件（或用到 `runtime.GOARM` 之类按架构才有的常量）后先 `CGO_ENABLED=0 go build ./...` 三个都过一遍再推送。

**集成测试等内核就绪**：内核的 API 先于配置应用完成就能应答，只等 API 就发请求会偶发失败。启动真实内核的测试用 `startKernel`（`internal/kernel/mihomo/reload_integration_test.go`），它经代理端口实际转发成功才算就绪；挑端口用 `freePort`（TCP 和 UDP 都空闲）。

### 9.1 迭代完成标准

每个迭代都必须满足（详见 `AGENTS.md` 第 6 节）：

1. 新增和修改的代码有单元测试；核心逻辑包行覆盖率 ≥ 80%。
2. 全量回归：`go test -race ./...`、`npm run typecheck`、`npm run test` 全部通过。
3. 有用户可见变化的迭代新增或更新端到端用例；**完整**端到端测试（`make e2e`）通过；涉及内核交互的集成测试通过。
4. `progress.md` 记录测试结果和覆盖率，`development.md` 勾选任务。

### 9.2 测试替身

| 依赖 | 单元测试中的替身 |
|---|---|
| 内核 API（热加载、provider、connections） | `httptest.Server` 模拟 Clash API |
| `KernelController` | 记录调用的假实现，可设定返回错误 |
| `DirectDialer` / 订阅下载 | `httptest.Server` + 注入的 dialer |
| 内核校验（`mihomo -t`） | 单元测试用假的校验函数；真实校验放集成测试 |
| 时间、随机数（token） | 可注入的时钟和随机源 |
| SQLite | 每个测试用临时目录里的新数据库 |

### 9.3 端到端测试

**分层**

| 层 | 测什么 | 环境 | 何时跑 |
|---|---|---|---|
| 页面级 | 用户在浏览器里的完整流程，后端和内核都是真的 | Playwright + 真实 `junction` + 真实 mihomo（不开 TUN）+ 本地假服务器 | 每个迭代提交前、CI 每次推送 |
| 接口与流量级 | 经 API 修改配置后，流量真的按规则走；热加载不断连接；订阅端口隔离 | `go test -tags e2e`：启动 `junction` 和 mihomo，客户端经 mixed 端口发请求，用 `/connections` 断言命中规则和链路 | 每个迭代提交前、CI 每次推送 |
| 系统级 | 透明代理、TUN、DNS 劫持与防泄漏、IPv6、安装 / 卸载、内核更新服务与权限边界 | 本地 Linux 虚拟机（可选：目标小主机），`test/system/*.sh` 脚本（`curl`、`dig`、`nslookup` 断言） | 每个里程碑结束、发版前；不进 CI |

**测试环境（页面级、接口与流量级）**

- `test/e2e/harness/`：启动脚本，在临时目录里准备数据目录，按顺序启动（页面级用 `harness/cmd/e2e-env`：junction 端口 4173，控制端口 4174 提供 `POST /reset` 重建数据并重启 junction、`GET /probe` 经内核访问假目标网站、`POST /kernel/stop` 和 `/kernel/start` 结束 / 再启动内核进程；用例串行、每个用例开始前重置）：
  1. **假服务器**（Go 写的小程序）：提供固定内容的订阅（Clash YAML / base64 / 返回 404 / 返回网页 / 直连不通）、含三个节点的订阅 `/sub/regions`、规则集文件、测速地址 `/generate_204`、一个用作“目标网站”的 HTTP 服务；另有一个最小的 DNS 应答器（A 查询回答 127.0.0.1），用例把它配成内核的 DNS 上游；
  2. **代理节点**：几个最简的 SOCKS5 假节点（`harness/node.go`），统计经过它的连接数，让“走代理”的流量可被区分；其中三个带“身份”——访问探测接口时分别回答香港、日本、不应答，出口地区探测用例靠它们得到不同的地区；
  3. **被测 mihomo**：不开 TUN，只开 mixed 端口；
  **内核安装目录**：`<临时目录>/kernels/mihomo/<真实版本>/mihomo` 是真实内核的一份拷贝，`current` 链接指向它；内核和管理服务都经 `current` 用内核（`MIHOMO_BIN`、`KERNELS_DIR`），在线更新切换的就是它。**假的 GitHub**：假服务器上的 `/github/repos/<owner>/<repo>/releases` 和发布文件下载 `/MetaCubeX/mihomo/releases/download/<版本>/<文件>`；`RELEASE_API_BASE`、`RELEASE_DOWNLOAD_BASE` 指向它，不访问真的 GitHub。每个版本对应一个在线更新场景：真实的上一个版本（`deploy/kernels.lock` 的 `MIHOMO_PREVIOUS_VERSION`，`fetch-kernels.sh` 把它的原始发布文件下载为 `mihomo-previous.gz`）能正常更新过去；`v1.19.99` 是包着真实内核的脚本，起来后报的版本号不对 → 健康检查不过、自动切回；预发布版 `v1.19.99-alpha.1` 校验配置必然失败；`v1.19.1` 的发布文件和 sha256 对不上；`v1.19.0` 没有本平台文件。每个用例开始前把内核安装目录恢复成只有真实内核的版本。
  4. **被测 `junction`**：`PROBE_URL` 指向假探测接口；`CONTROLLER=command`、`KERNEL_CONTROL_CMD` 指向 `e2e-env` 自己——它带 `restart` 参数启动时是客户端模式，经控制端口停掉内核再启动；带 `status` 时报内核服务的状态（内核进程在——哪怕被 `POST /kernel/freeze` 暂停——就是 `active running`，不在时不提供状态）；带 `update <实例>` 时代替 root 更新服务直接运行 `junction kernel-update`（报告写到 `UPDATE_REPORT_DIR=<临时目录>/update`）。管理服务把它当成“监管内核的服务”（看门狗的重启、内核在线更新都走这里）；其余与生产一致。
- 全部只监听 `127.0.0.1` 的随机端口，不访问外网；每个用例使用全新的数据目录。
- `make e2e`：构建前端和 `junction` → 启动环境 → 跑 Playwright 和 `go test -tags e2e` → 收集截图、trace、日志到 `test/e2e/artifacts/`。
- 本地运行：未设置 `MIHOMO_BIN` 时，`make e2e` 按本机平台（含 `darwin-arm64` / `darwin-amd64`）用 `scripts/fetch-kernels.sh` 下载并校验内核到 `.cache/kernels/`；修改 `deploy/kernels.lock` 后删除该目录重新下载。

**用例清单（随迭代逐步补齐）**

| 用例 | 层 | 引入迭代 |
|---|---|---|
| 登录、退出、未登录跳转 | 页面 | M1-I9 / I10 |
| 结束内核进程 → 不刷新页面出现告警 → 在告警里重启内核 → 恢复 | 页面 | M4-I1 |
| 下载备份 → 改配置 → 导入备份 → 配置和历史回到备份时的样子、订阅重新拉取；不是备份的文件被拒绝 | 页面 + 流量 | M4-I2 |
| 内核版本：当前 / 已安装 / 更新 / 预发布的标记、不能安装的原因、含预发布版、取不到发布信息时的降级；手机上列表不横向滚动 | 页面 | M4-I3 |
| 内核在线更新：更新到另一个真实版本再切回、sha256 不一致中止、新版本校验配置失败中止、健康检查不过自动切回；更新历史；代理照常工作 | 页面 + 流量 | M4-I5 |
| 自动检查与更新：启动后「设置」菜单出现新版本提醒、关掉提醒后消失；不在空闲时段时等着，改成包含此刻的时段后自动执行、记入历史并标“自动”、失败的版本不再重试 | 页面 + 流量 | M4-I6 |
| 无响应时自动重启：开启后暂停内核进程 → 告警“内核没有响应” → 到时自动重启并恢复、设置页记下最近一次；默认关着时只告警 | 页面 + 流量 | M4-I7 |
| 出口地区自动探测：探测过的订阅换了地址（新地址没有日本节点）并应用 → 后台重新探测 → 日本分组消失、留作未应用的修改；高级页的设置保存后立即生效 | 页面 + 流量 | M4-I8 |
| 新增规则 → 应用失败并定位到出错行 → 修正后应用成功 → 流量命中新规则 | 页面 + 流量 | M1-I10 |
| 拖动排序、批量启用 / 停用、丢弃修改、查看差异 | 页面 | M1-I10 |
| 两个标签页并发编辑 → 409 | 页面 | M1-I10 |
| 连续应用 20 次规则修改，持续请求不中断 | 流量 | M1-I8 |
| `/kernel/*` 白名单：拦截 `PUT /configs`、`/upgrade`，PATCH 字段过滤 | 接口 | M1-I11 |
| 首次启动初始化、配置文件丢失后重写 | 接口 | M1-I12 |
| 订阅预检（404 / 网页 / 正常 / 经分组拉取）→ 应用 → 节点数核对 | 页面 + 接口 | M2 |
| 手动订阅：粘贴 `socks5://` 分享链接 → 测试 → 保存 → 分组引用 → 应用 → 流量经过节点；节点打码与二次确认显示 | 页面 + 流量 | D55 |
| 分组编辑与节点预览、规则集（远程 + 手动）、DNS 设置 | 页面 | M2 |
| 历史版本差异与回滚 | 页面 | M2 |
| 运行时页面：切换节点、测速、断开连接、日志；设置页：临时改运行模式、DNS 查询、重启内核后恢复 | 页面 | M3 |
| 入站：添加、端口冲突提示、未应用提示、应用后二次确认显示分享链接和二维码、密钥打码、删除确认（`inbounds-share-apply.spec.ts`）；三种出口的真实流量（`inbound_traffic_test.go`） | 页面 + 流量 | M9-I1 |
| 导出经家里上网：选入站、预览只有打码的家里节点、拉取不含订阅、打开“同时带上订阅节点”、被使用的入站不能删除（`exports-via-home.spec.ts`）；手机按导出的家里节点连回入站访问网站（`TestExportViaHome`） | 页面 + 流量 | M9-I2 |
| 导出单独分流：经家里只能独立规则（排序、兜底）、预览与拉取只有自己的规则、改回订阅节点时“家里”目标报错定位到第几条、切回沿用主规则、从主规则复制（`exports-extra-rules.spec.ts`） | 页面 + 接口 | D59、D61 |
| 分组流量：经嵌套分组的连接两层都计入、直连列为未经分组、切换统计范围（`overview-group-traffic.spec.ts`） | 页面 + 流量 | 分组流量 |
| 规则命中测试（连接成功 / 被拒绝 / 连接失败都读出命中的规则）；出口地区探测（经带“身份”的假节点读出地区 → 生成地区分组 → 应用 → 内核里有这些分组）；手机布局：对话框和抽屉不超出屏幕 | 页面 + 流量 | M3 |
| 切换到 sing-box（不兼容拦截 → 修正 → 切换成功） | 页面 + 流量 | M6 |
| 导出：新建链接、二维码、预览打码与二次确认显示完整节点、下载文件、局域网 `/sub/:token` 拉取与访问统计、重置与删除失效；公网端口只有 `/sub/:token`、限流与封禁（M7-I2）；开启公网访问与订阅端口启停、配置示例、未允许公网的链接 404、允许后公网拉取、可达检测给出原因（M7-I3） | 页面 + 接口 | M7 |

**系统级脚本（`test/system/`）**

- 目标机器由环境变量 `JUNCTION_TEST_HOST`（`user@host`，要求 SSH 密钥登录和免密 sudo）指定，默认指向本地 Linux 虚拟机；在小主机上复验时改为小主机（可选）。可写在仓库根目录的 `.env` 里（已被 `.gitignore` 忽略）。文档和脚本里不写具体地址。
- `transparent.sh`：安装后经接口开 TUN；用网络命名空间 `jdev` 模拟网关和 DNS 指向小主机的设备，验证 DNS 劫持（fake-ip）、按规则直连 / 拒绝、`exclude-uid`（T3）、连续热加载不重建 TUN 且设备的长下载不断；关闭 TUN 后恢复。开 TUN 前挂 15 分钟后自动停内核的保险定时器；`KEEP=1` 失败时保留现场。测试机装了 docker 时临时放行测试网卡的转发。
- `dns.sh`：安装后经接口配置 fake-ip、国内域名判定（手动规则集）、国内返回真实 IP、关闭 IPv6，直接向内核 53 端口查询：国内域名真实 IP、其他域名 fake-ip、排除项、无 AAAA、防泄漏配置已渲染；关闭真实 IP 后国内域名也变 fake-ip。DoT 拦截与泄漏检测需要真实节点和设备，留到小主机复验。
- `native-install.sh`：打包 → 安装（polkit）→ 服务、属主权限、登录、反代、权限边界、管理服务宕机不影响内核 → 应用一次修改后升级（数据保留、内核不重启）→ 卸载（宿主机设置恢复、数据保留）→ 用 sudoers 重装（沿用数据、sudo 退路）→ `--purge`。
- `docker.sh`：在装了 docker 的 Linux 上（CI 的 `docker` job）运行镜像：首次启动与密码、不支持 TUN（页面标志、应用被拒、DNS 不占 53）、uid 与权限边界（内核目录、报告目录、其他 s6 服务）、经 s6 重启内核、崩溃拉起计数、管理服务停掉代理照常、经 s6 更新服务在线更新内核（真实 GitHub）、不合法的更新请求被忽略、重启容器后数据和内核版本保留、docker → native 与 native → docker 的数据目录迁移。
- `controller-systemd.sh`：交叉编译 `internal/controller` 的 systemd 集成测试，在测试机上装临时 unit `junction-test-kernel.service`，以 root 和无授权用户各跑一次，结束时删除。
- 结果记录到 `progress.md` 对应里程碑的日志里。

---

## 10. 里程碑任务拆解

### 内核行为实测（本地，随对应迭代进行）

在本地对固定内核版本实测（Linux 专属行为用本地 Linux 虚拟机或容器），在下列迭代中完成，结论写回设计文档第 4、17 节，必要时新增决策记录（决策 D31）。内核版本以 `deploy/kernels.lock` 为准。

- [x] T5 `-t` 指向共享目录时 geo 加载与下载（M1-I6，结论见设计文档第 17 节）
- [x] T1 热加载停顿与丢连接（provider 缓存新 / 旧）（M1-I7 无订阅、M2-I2 订阅缓存场景，结论见设计文档第 17 节）
- [x] T2 `tun` 段不变时热加载是否重建网卡（M1-I8，结论见设计文档第 17 节）
- [x] T4 `store-selected` 在热加载 / 重启后保留选择（M1-I7）
- [ ] T6 需要重启才生效的字段清单（已测：mixed-port、TUN 开关、TUN MTU 都可热加载；其余字段随 M2 通用设置页实测）
- [x] T3 `exclude-uid` 在 native + systemd 下是否生效（M1-I14，测试机，`test/system/transparent.sh`）
- [x] T8 native 模式下 polkit 授权的 D-Bus reload / restart 可用；无 polkit 时 sudoers 退路可用（M1-I13，测试机 Ubuntu 24.04，`test/system/native-install.sh`）
- [ ] T7 sing-box SIGHUP 重载中断时长（M6）

### 小主机复验（可选，最后进行）

- [ ] 记录小主机型号、系统、CPU 架构、内核版本，确认 nftables 和 `/dev/net/tun`
- [ ] 在小主机上跑系统级脚本，结论与本地不一致时写回设计文档

### M1 最小可用（2～3 周，只做 native 部署）

按迭代逐个完成，每个迭代都满足 9.1 的完成标准后再开始下一个。

| 迭代 | 交付（可独立验证） | 验收 |
|---|---|---|
| I1 | 仓库骨架：`go.mod`、`cmd/junction`（`version` 子命令）、`config`（环境变量解析）、CI 跑 `go test -race` 和前端 typecheck / Vitest；**端到端框架**：`test/e2e/harness`（假服务器 + 启动脚本）、Playwright 工程、`make e2e`、一个冒烟用例 | CI 绿（含 e2e 冒烟）；`config` 单测覆盖默认值、缺失必填项 |
| I2 | `model`：Snapshot 类型（与前端 `types.ts` 对齐）、规范化哈希、条目差异 | 单测：改回原样哈希不变、各类实体增删改与规则排序的差异 |
| I3 | `store`：SQLite、迁移、工作副本读写、`If-Match` 乐观锁、版本表、状态表 | 单测：版本冲突返回冲突错误、迁移可重复执行、回滚快照读写 |
| I4 | `check`：规则相关结构检查（目标存在、MATCH 在最后、值非空、只拒绝新引入的错误） | 单测覆盖每条检查和“已有错误不阻塞新修改” |
| I5 | `kernel/mihomo` 渲染：基础设置 + 规则（行号映射、打码） | golden 测试；打码不泄露订阅地址 |
| I6 | 内核校验：调用 `mihomo -t`，错误按行号回填到条目 | 单测（假校验输出解析）+ 集成测试（真实二进制） |
| I7 | `controller`：`KernelController` 接口 + systemd D-Bus 实现；热加载客户端（`PUT /configs`） | 单测（假 D-Bus、`httptest` 模拟 Clash API）；集成测试对真实 mihomo 热加载 |
| I8 | `apply`：锁、步骤事件、原子写文件、超时重试、失败恢复、记录版本 | 单测覆盖成功、校验失败、热加载超时重试、明确失败恢复上一版；流量级 e2e：连续应用不中断 |
| I9 | `/api`：登录、state、rules、diff、discard、validate、apply（SSE）、preview | `httptest` 单测覆盖 401 / 409 / 422 / 423 和 SSE 事件顺序 |
| I10 | 前端规则页、状态栏、应用弹窗接真实接口（其余页面仍用 mock） | Vitest（接口层、状态管理）+ 页面级 e2e：登录、规则新增 → 失败定位 → 修正应用 → 流量命中、排序、丢弃、差异、并发 409 |
| I11 | `/kernel/*` 白名单反代（含 WebSocket）+ 托管 zashboard | 单测：白名单放行 / 拦截、PATCH 字段过滤、secret 注入 |
| I12 | `junction init` 首次初始化 + `exclude-uid` 自动注入自身 uid | 单测：空库初始化、配置丢失重写、uid 注入 |
| I13 | native 部署：`kernel-run`、三个 unit、polkit / sudoers、`install.sh` / `uninstall.sh`、多架构发行包 | 虚拟机上安装 / 升级 / 卸载；权限边界测试 |
| I14 | 系统级端到端：native 旁路由 + TUN（本地 Linux 虚拟机；小主机复验可选） | `test/system/` 脚本 + 设计文档第 19 节中 M1 相关项 |

后续里程碑（M2–M8）在开始时同样先拆成迭代，写进本节后再动手。

### M2 配置编辑（1～2 周）

| 迭代 | 交付 | 验收 |
|---|---|---|
| I1 | 分组：接口（新建 / 修改 / 删除、排序，被引用不能删）；结构检查（名称、类型、成员与订阅存在、空分组、filter / exclude-filter 按 regexp2 校验、测速参数）；分组页接入（节点预览待 I2、出口探测待 M3） | 单测覆盖每条检查与接口；页面级 e2e：新增 → 规则引用 → 应用、被引用不能删、拖动排序 |
| I2 | 订阅：预检（DirectDialer 直连、UA、复用 mihomo 解析计数、filter 后节点数）、暂存表、经分组拉取、应用时写订阅缓存（含目录权限）、应用后节点数核对、立即更新；订阅页接入；分组节点预览；T1 订阅缓存场景 | 单测（假订阅服务器：404 / 网页 / 正常 / filter 后 0 个）；e2e：预检 → 应用 → 节点数一致 → 流量经节点 |
| I3 | 规则集：远程（mrs / yaml / text，mrs 只用于 domain / ipcidr）+ 手动（条目校验定位到行、计数、渲染）、改名同步引用；规则集页接入 | 单测；e2e：手动规则集写错一行被拒并定位 → 修正应用 → 命中 |
| I4 | 通用设置页 + mihomo 原始覆盖（深度合并、越界检查）+ 完整配置预览；`dns.sh` 系统测试 | 单测（合并、越界）；e2e：改设置应用、原始覆盖写 `rules:` 被拒 |
| I5 | 历史与回滚：版本列表、条目 / YAML 差异、回滚（载入草稿后应用）；历史页接入 | 单测；e2e：回滚生成新版本、工作副本回到旧值 |

- [x] I1 分组
- [x] I2 订阅
- [x] I3 规则集
- [x] I4 通用设置、原始覆盖、预览
- [x] I5 历史与回滚
- [x] 订阅 / 规则集缓存目录的权限：`junction init` 预先以 junction 用户建好 `providers/proxy`、`providers/rule`，内核（root）在里面写的缓存文件可以被管理服务原子替换（测试机验证）
- [x] 保存时的结构检查补齐 `mihomo -t` 拦不住的项：分组 filter regexp2（I1）；手动规则集条目（I3）；`mrs` 只用于 domain / ipcidr（I3）；订阅 / 规则集的拉取分组存在（I2 / I3）

### M3 运行时与工具（1～2 周）

| 迭代 | 交付 | 验收 |
|---|---|---|
| I1 | 实时数据：运行时接口层改为经 `/kernel/*` 的真实接口（WS `/traffic` `/memory` `/connections` `/logs`，断线自动重连）；概览、连接（筛选、断开单条 / 全部）、日志页接入 | Vitest（数据转换、重连）；e2e：经内核发起连接 → 连接页可见 → 断开；日志页出现对应日志 |
| I2 | 代理页（分组与节点、切换、固定 / 取消固定、单节点 / 整组测速、订阅流量与到期、立即更新、健康检查）与运行规则页（规则与命中、规则集条目与更新）接入 | Vitest；e2e：切换分组选择后流量走新出口、测速出结果、运行规则页列出生效规则 |
| I3 | 设置页接入（模式、临时日志级别、更新 Geo、清 fake-ip / DNS 缓存、DNS 查询、重启内核二次确认；内核切换 / 在线更新置灰并注明 M4 / M6）；撤掉 zashboard（托管、下载、占位入口） | e2e：改模式生效、DNS 查询、重启内核后恢复；`/ui/` 不再存在 |
| I4 | 规则命中测试 `POST /api/rules/test`（经内核代理端口 CONNECT，在 `/connections` 按本地端口找到连接读 rule / chains 后断开）；规则页入口 | 单测（假内核）；集成测试（真实内核命中规则 / 规则集）；e2e：输入域名显示命中的规则与出口 |
| I5 | 出口地区探测 `POST /api/probe-regions`（mihomo adapter 经 DirectDialer 自己拨号，并发 5、超时 10 秒）与地区分组（`订阅名-国家` + `未分类` 兜底），结果写草稿 | 单测（假节点 / 假 ipinfo）；e2e：探测 → 生成地区分组 → 应用 |

- [x] I1 实时数据：概览、连接、日志
- [x] I2 代理、运行规则
- [x] I3 设置页、撤掉 zashboard
- [x] I4 规则命中测试
- [x] I5 出口地区探测与地区分组
- [x] 高级页（预览、原始覆盖）：已在 M2-I4 完成

### M4 运维（1～2 周）

| 迭代 | 交付 | 验收 |
|---|---|---|
| I1 | 看门狗：管理服务定时探测内核 API，连续失败判定为无响应并记日志；`GET /api/kernel` 带上状态（是否响应、从何时开始、内核服务的状态）；所有页面顶部显示告警并给出重启入口。只检测和告警，不自动重启内核（决策 D40） | 单测（假探测、假服务状态）；e2e：结束内核进程 → 页面出现告警，内核恢复 → 告警消失 |
| I2 | 备份导出 / 导入：`GET /api/backup` 下载数据库快照；`POST /api/backup/restore` 导入（先校验备份里的配置，通过后整体替换配置和历史，保留本机的登录密码和内核 secret，导入后自动应用）；设置页入口 | 单测（快照一致、导入替换、保留本机设置、拒绝不是备份的文件）；e2e：下载 → 改配置 → 导入 → 配置回到备份时的状态并已应用 |
| I3 | 内核版本列表：GitHub Releases 客户端（版本、发布时间、说明、文件的 sha256；缓存，接口地址可配置）；已安装版本和当前版本（扫描内核目录）；`GET /api/kernel/versions`；设置页显示 | 单测（`httptest` 假 GitHub）；e2e：列表显示当前版本、已安装版本和可更新到的版本 |
| I4 | 更新服务 `junction kernel-update <内核>-<版本>[-<下载方式>]`（下载、校验 sha256、解压到版本目录、用新版本校验当前配置、切换 `current`、保留 3 个版本），结果写进报告文件；native 的模板 unit 和 polkit / sudoers 规则；`KernelController` 增加启动更新服务的方法，并在 `junction serve` 里接上控制器 | 单测；系统级测试（测试机上经 systemd 启动）；权限边界（junction 用户不能直接写内核目录） |
| I5 | 更新编排与界面：`POST /api/kernel/update`（事件流）、`POST /api/kernel/rollback`；重启内核 → 健康检查（API、版本号、代理端口），30 秒内不通过自动回滚；更新历史；设置页的更新 / 回滚 / 历史 | e2e：更新成功、sha256 不一致中止、新版本校验配置失败中止、健康检查失败自动回滚、回滚 |
| I6 | 自动更新：`/api/kernel/update-policy`（提醒默认开、自动更新默认关、空闲时段）；每天检查，有新稳定版时页面提示，开启自动更新后在空闲时段执行 | 单测；e2e：检查更新后的提示；自动更新在空闲时段执行 |
| I7 | 看门狗自动重启（决策 D42）：`/api/kernel/watchdog-policy`（开关默认关、无响应多久后重启、两次自动重启的最短间隔）；只在“进程在运行但不响应”时经 `KernelController.Restart` 重启；`GET /api/kernel` 带最近一次自动重启；设置页配置 | 单测（假时钟、假服务状态：到时重启、间隔内不重启、正在启动 / 已经失败 / 没有监管者时不重启、关着时不重启）；e2e：开启后让内核不响应 → 自动重启并恢复 |
| I8 | 出口地区自动探测（决策 D41）：`/api/probe-policy`（地址变化后默认开、每天默认关、时间默认 04:00）；应用成功后对地址变了的、探测过的订阅后台探测；每天定时探测；结果按“保存即应用”应用或留作未应用修改；「配置 › 高级」配置 | 单测（触发条件、版本号变化时放弃、与手动探测互斥、假时钟定时）；e2e：改订阅地址并应用 → 地区分组自动更新 |

- [x] I1 看门狗
- [x] I2 备份导出 / 导入
- [x] I3 内核版本列表
- [x] I4 更新服务与内核控制器（含测试机上的系统级验证 `test/system/kernel-update.sh`）
- [x] I5 更新编排、自动回滚、更新历史与界面
- [x] I6 自动更新
- [x] I7 看门狗自动重启（D42）
- [x] I8 出口地区自动探测（D41）

### M5 macOS 桌面客户端（4～6 周）

设计见 `docs/superpowers/specs/2026-12-08-desktop-design.md`（决策 D53）。

- [ ] I1 实测：macOS 上 `exclude-uid` 是否生效、`IP_BOUND_IF` 绕开 TUN（TCP + DNS）、TUN 开关 / 内核被杀 / 休眠唤醒 / 切网后的路由与 DNS（实测工具 `bindprobe` 和脚本已提交，未跑；实现按“绑定网卡可行”先行，见 D54）
- [x] I2 darwin `DirectDialer`：绑定物理网卡 + 默认网卡探测
- [x] I3 helper：白名单操作、对端 uid 校验、内核监管与退避、安装 / 卸载（复制到 root 目录并校验 sha256）
- [x] I4 `controller.Helper`、`CONTROLLER=helper`、macOS TUN 渲染（golden + 真实 `mihomo -t`）
- [x] I5 系统代理：开启、恢复原设置、异常清理、内核起不来时清除
- [x] I6 Tauri 壳：拉起 / 重拉管理服务、token 注入、窗口、退出即关闭代理
- [x] I7 托盘菜单（TUN 经应用流程、系统代理、状态、退出）与开机自启
- [x] I8 桌面端能力声明：旁路由专属功能隐藏 / 置灰并说明原因
- [ ] I9 打 `.dmg`、App 内新版本提示：本地打包脚本与新版本提示已完成；CI 打包未接入（私有仓库的 macOS runner 按 10 倍计费，待用户确认）

### M6 sing-box（2～3 周）

- [ ] sing-box 适配器：渲染、`check`、SIGHUP 重载、白名单
- [ ] 节点转换（协议映射表）与管理服务定时拉订阅、空闲时段重载
- [ ] 能力声明、前端置灰、切换内核流程
- [ ] golden + 真实 `sing-box check`

### M7 导出与公网访问（3～5 天）

| 迭代 | 交付 | 验收 |
|---|---|---|
| I1 | 客户端模式渲染与局域网导出：按已应用版本以 mihomo 客户端模式渲染（订阅写真实地址，不带控制接口 / secret / 旁路由 TUN 项，可选通用 TUN，DNS 监听改为 `127.0.0.1:1053`）；`export_links` 与 `ban_list` 迁移、token（≥ 128 位随机、SHA-256 哈希 + AES-GCM 加密、常量时间比较）、备份兼容；`/api/exports` 增改删 / 重置 / 预览（`?reveal=1`）/ 下载、管理端口 `GET /sub/:token` 与局域网访问记录；导出页接入并移除 `Pending` 占位 | 单测（golden + 真实 `mihomo -t`；不含 secret / exclude-uid / auto-redirect）；e2e：新建链接、二维码、预览打码与确认显真址、下载、局域网 `/sub/:token` 拉取与计数、重置与删除失效 |
| I2 | 独立订阅端口与限流封禁：`internal/publicsrv` 独立监听（环境变量 `PUBLIC_LISTEN_ADDR` 或公网访问设置），路由只有 `GET /sub/:token`，其余路径与方法一律 404；常量时间比较、错误统一 404、只信任可信代理的 `X-Forwarded-For`（右起剥离可信代理）、每 IP 每分钟 10 次限流（429）、10 分钟错误 5 次写 `ban_list` 封禁 1 小时（封禁期统一 404）、记录 `public` 来源统计 | 单测（可注入时钟）；接口级 e2e 与安全测试：订阅端口其他路径 404、伪造 XFF 仍按真实 IP 限流、错误 token 第 5 次后封禁 1 小时 |
| I3 | 公网访问设置与可达检测：`GET / PUT /api/public-access`（总开关、`https://` 公网地址、订阅端口监听动态启停、可信代理校验）、每个链接单独 `allowPublic`；反向代理配置示例（Caddy / nginx / Cloudflare Tunnel）；`POST /api/public-access/test` 经 `DirectDialer` 与一次性探测 nonce 检测公网可达与端口隔离 | 单测（TLS 假反代覆盖正常穿透 / 未转到订阅端口 / 误指管理端口 / 连接失败）；e2e：未允许公网的链接在公网端口 404、配置示例、可达检测 |

- [x] I1 客户端模式渲染与局域网导出（导出页接入）
- [x] I2 独立订阅端口与限流封禁
- [x] I3 公网访问设置与可达检测

### M8 docker 部署（3～5 天，最后实现）

用户要求一次迭代完成（M8-I1），实现细节见决策 D48。

- [x] `KernelController` 的 s6 实现
- [x] `deploy/docker`：Dockerfile（多阶段）、s6 服务（init-config / kernel / manager / kernel-update）、compose（host 网络，不加 `NET_ADMIN`、不挂 TUN）；不需要 `host-setup.sh`（D48）
- [x] CI 镜像发布（D44）：推送 `pre-release` / `main` 时构建 amd64 / arm64 / armv7 多架构镜像，推送到 `ghcr.io/jinglu99/junction`，标签为版本号加 `pre-release` / `latest`
- [x] docker 模式不支持 TUN（D43）：设置页开关置灰并说明原因、服务端拒绝开启；迁移来的数据开着 TUN 时 `junction init` 拒绝启动并提示
- [x] 镜像固定内核版本并校验 sha256；uid 10010
- [x] docker ↔ native 数据目录迁移测试（`test/system/docker.sh`）

### 手动订阅（决策 D55，在 `feat/M5-desktop` 上开发）

| 交付 | 验收 |
|---|---|
| 订阅增加 `kind: manual` / `content`：保存时按内核方式解析（分享链接含 `socks5://`、`http(s)://`，Clash YAML，base64），filter 后 0 个节点拒绝；渲染为 `type: file` provider，应用时写入订阅缓存（失败恢复、内容不变不重写、来源变化时处理旧缓存）；接口 / 历史打码、保留原内容、二次确认显示；差异“内容已修改”；`POST /api/subscriptions/test` 支持只解析内容；状态接口给出待应用的节点数；订阅页“订阅地址 / 手动填写”切换 | 单测（解析、检查、写缓存、渲染 golden、打码与保留、导入备份不拉取）；真实 `mihomo` 加载 `socks5://` / `http://`；e2e：手动填写 → 测试 → 保存 → 应用 → 流量经节点、内容打码与显示 |

- [x] 手动订阅

### 概览页快捷开关（决策 D57，在 `feat/M5-desktop` 上开发）

| 交付 | 验收 |
|---|---|
| `PUT /api/tun`（两种模式都有，与托盘的 `/api/desktop/tun` 同一实现，历史说明分别为“概览”“托盘”；docker 部署拒绝开启）；概览页“快捷开关”卡片：运行模式（临时）、TUN（有草稿 / docker 置灰并说明，旁路由二次确认）、桌面版系统代理 | 单测（非桌面版切换、docker 拒绝、原有托盘用例）；Vitest（接口、置灰原因）；e2e：切运行模式生效、有草稿时 TUN 置灰、docker 置灰、桌面版显示系统代理 |

- [x] 概览页快捷开关

### M9 入站（决策 D51）

- [x] I1 Shadowsocks 2022：模型（`inbounds`）、保存时检查（名称、端口冲突、出口、加密方式与密钥长度）、渲染 `listeners`（打码、客户端导出不带）、原始覆盖禁写 `listeners`、接口（增删改、重置密钥、分享、对外地址）、入站页、`ss://` 链接与二维码；集成测试与端到端测试
- [x] I2 导出经家里上网（D58）：导出链接选入站（`via_inbound`，迁移 008）、客户端渲染只带家里节点、被使用的入站不能删除、导出页“上网方式”；端到端测试含经导出节点的真实流量
- [ ] I3 VLESS Reality：X25519 密钥对、UUID、short-id、伪装网站设置、`vless://` 链接；本地 TLS 服务代替伪装网站做端到端测试

### 导出单独分流（单个迭代，D59）

- [x] 方案 A：导出链接的额外规则与兜底目标（迁移 009、保存与导出时校验、客户端渲染额外规则在前并改写兜底、“家里”目标、规则集按 ID 引用）、导出页“额外规则 / 兜底”、备份兼容
- [x] 方案 B（按 D61 改为按上网方式决定）：独立规则（迁移 011）、经家里只能独立规则、只经家里不导出分组、从主规则复制、旧链接启动时转换、导出页“规则来源”

### 导出经家里的分组整理（D60）

- [x] 只经家里时去掉只剩“家里”的分组（已被 D61 取代：只经家里时不导出分组）
- [x] “同时带上订阅节点”（`with_nodes`，迁移 010）：手动选择分组“家里”排最前，自动类分组只放订阅节点；导出页开关与标签

### 分组流量统计（单个迭代，D50）

- [x] `kernel.TrafficSource` 可选能力，mihomo 经 `GET /connections` 读每条连接的累计流量；集成测试确认嵌套分组的链路顺序
- [x] `internal/traffic`：按连接读数差累计到链路上的每个分组、未经分组、合计；启动时只记起点；汇总（改名显示新名称、已删除标记）
- [x] 存储：`group_traffic` 表，每分钟和退出时写入，失败留到下次，保留 90 天
- [x] `GET /api/traffic/groups?range=today|7d|30d`；内核不支持时返回原因
- [x] 概览页「分组流量」卡片（今天 / 近 7 天 / 近 30 天、已删除标记、说明短连接和嵌套重复计入）；e2e `overview-group-traffic.spec.ts`

### M10 旁路由能力补齐与体验增强（规划，未开始）

来源：与 OpenClash 的对比（2026-12-09）。下表只是候选清单和建议顺序，**不代表方案已定**：每个迭代开始前先确认范围和做法，标“未决”的先在 `decisions.md` 做出决策，标“需实测”的先按 AGENTS.md 第 6.5 节在本地对固定内核版本实测。只针对旁路由（native / docker）；桌面版不适用的功能按能力声明隐藏或置灰并说明原因。

**A. 旁路由能力补齐**

| 迭代 | 交付（候选） | 说明 / 前置 |
|---|---|---|
| I1 | 设备识别与命名：读邻居表（`/proc/net/arp` / `ip neigh`，可选读 DHCP 租约文件）列出局域网设备，按 MAC 命名；概览、连接页按设备名显示来源 | 不扩大管理服务权限；docker（host 网络）能否读到需确认 |
| I2 | 按设备分流：每台设备选“走主规则 / 全部直连 / 固定分组”，渲染为排在最前的 `SRC-IP-CIDR` 规则；设备 IP 变化时提示 | 依赖 I1；需要设备固定 IP（主路由 DHCP 绑定），页面说明 |
| I3 | 大陆 IP 绕过 TUN：所选 ipcidr 规则集经 mihomo TUN 的 `route-exclude-address-set` 在路由层直接绕过，不进内核匹配 | 需实测：auto-redirect 下是否生效、规则集更新后是否同步、对 DNS 的影响；不另写防火墙脚本（红线 1） |
| I4 | IPv6 透明代理：开关、DNS 返回 AAAA、TUN 的 IPv6 路由；关闭时维持现在的提示 | 需实测：mihomo TUN + auto-redirect 的 IPv6 行为、主路由下发 IPv6 时设备的出口 |

**B. 配置便利**

| 迭代 | 交付（候选） | 说明 / 前置 |
|---|---|---|
| I5 | 规则模板：内置几套常用分流方案（国内直连 + 常用服务分组 + 兜底等），导入后生成结构化的规则、分组、规则集写入草稿，名称冲突时列出让用户选择 | 不做订阅转换服务（设计文档第 1.3 节）；模板随程序发布 |
| I6 | 导入现有 Clash / mihomo 配置（ShellCrash、OpenClash 生成的完整配置）解析为结构化数据，无法表示的部分列出或放进原始覆盖 | **未决**（设计文档第 17 节），先做决策 |
| I7 | 逻辑规则 `AND / OR / NOT` | **未决**（设计文档第 17 节），先做决策；sing-box 映射随 M6 |
| I8 | 草稿规则命中测试：对未应用的草稿测试命中哪条规则 | 需设计：可能要临时起一个只做匹配的内核实例，与 D38 的运行中测试区分 |
| I9 | 多套方案与定时切换：保存多套命名方案，手动或按时间切换（例如晚上屏蔽某些网站） | 需设计：与“单一工作副本 + 线性历史”的关系 |

**C. 运维与可观测**

| 迭代 | 交付（候选） | 说明 / 前置 |
|---|---|---|
| I10 | 解锁检测：在出口地区探测的基础上，检测每个节点能否访问常见流媒体 / AI 服务，生成“可解锁”分组（自动生成，规则同 D41） | 检测地址可配置；结果写工作副本 |
| I11 | 通知：订阅快到期或流量快用完、内核无响应、自动更新失败、订阅拉到 0 个节点时推送到 Telegram / 飞书 / Webhook | 只发出、不新增入口；机器人 token 按凭据打码 |
| I12 | 统计增强：按设备的流量统计（依赖 I1，沿用 D50 的累计方式）、节点延迟与可用率历史曲线 | 分组流量已由 D50 完成 |
| I13 | 界面英文 | **未决**（设计文档第 17 节），先做决策 |

- [ ] I1 设备识别与命名
- [ ] I2 按设备分流
- [ ] I3 大陆 IP 绕过 TUN
- [ ] I4 IPv6 透明代理
- [ ] I5 规则模板
- [ ] I6 导入现有配置（未决）
- [ ] I7 逻辑规则（未决）
- [ ] I8 草稿规则命中测试
- [ ] I9 多套方案与定时切换
- [ ] I10 解锁检测
- [ ] I11 通知
- [ ] I12 统计增强
- [ ] I13 界面英文（未决）

---

## 11. demo 中的简化（正式实现时不要照搬）

| demo 做法 | 正式实现 |
|---|---|
| 数据存 localStorage，多标签页模拟并发 | SQLite + `If-Match` |
| 规则命中、出口探测、公网检测、订阅拉取、节点延迟都是模拟数据 | 真实网络操作 |
| 渲染、校验在前端（`mock/render.ts`） | 后端适配器 + 内核二进制校验 |
| 导出 token 在浏览器生成、明文保存 | 服务端生成，只存哈希 + 加密明文 |
| 运行时数据用定时器 | `/kernel/*` WebSocket |
| sing-box 节点 outbound 省略了凭据字段 | 完整协议映射 |
