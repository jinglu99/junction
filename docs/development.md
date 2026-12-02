# Junction · 开发文档

- 版本：v1.0（2026-12-02）
- 相关文档：[设计文档](design.md) · [决策记录](decisions.md) · [开发规范](../AGENTS.md)

---

## 1. 当前状态

| 部分 | 状态 |
|---|---|
| 设计 | 已完成评审，见 `docs/design.md` |
| 网页 demo（`web/`） | 已完成：全部页面可操作，数据由前端 mock（localStorage）模拟，用 Playwright 做过全流程回归 |
| 后端（Go 管理服务） | 未开始 |
| 部署（镜像、s6、宿主机脚本） | 未开始 |
| 实测（设计文档第 17 节 T1–T7） | 未开始，需要目标小主机 |

下一步：在目标小主机上完成实测（M0），然后进入 M1。

---

## 2. 仓库结构（目标）

```
junction/
├── AGENTS.md                  # 设计与开发规范（必读）
├── docs/
│   ├── design.md              # 设计文档
│   ├── development.md         # 本文
│   └── decisions.md           # 决策记录
├── cmd/junction/main.go       # 管理服务入口：serve / init / healthcheck 子命令
├── internal/
│   ├── config/                # 环境变量、路径、监听地址（全部可配置）
│   ├── model/                 # 实体、快照、规范化哈希、条目差异
│   ├── store/                 # SQLite：工作副本、版本、状态、导出、公网设置
│   ├── check/                 # 保存时的结构检查（只拒绝新引入的错误）
│   ├── inline/                # 手动规则集：校验、计数、各内核翻译
│   ├── kernel/                # KernelAdapter 接口、能力声明
│   │   ├── mihomo/            # 渲染（含客户端模式）、校验、热加载、白名单
│   │   └── singbox/           # 渲染、校验、SIGHUP 重载、节点转换、白名单（M6）
│   ├── controller/            # KernelController：s6 实现；桌面子进程实现（M5）
│   ├── dialer/                # DirectDialer：Linux 直连；macOS 绑定物理网卡（M5）
│   ├── apply/                 # 应用流程编排、全局锁、步骤事件、超时重试
│   ├── subscription/          # 预检、暂存、UA、解析（复用 mihomo 代码）、节点数核对
│   ├── probe/                 # 出口地区探测、地区分组生成
│   ├── ruletest/              # 规则命中测试（CONNECT + /connections）
│   ├── export/                # 客户端模式导出、token、访问记录
│   ├── httpapi/               # /api 路由、登录会话、If-Match、错误格式
│   ├── kernelproxy/           # /kernel/* 白名单反代（含 WebSocket）
│   ├── publicsrv/             # 订阅端口：只有 /sub/:token、限流、封禁、可信代理
│   └── webui/                 # embed 前端构建产物
├── web/                       # 前端（Vite + Vue 3 + Element Plus），当前为 demo
├── deploy/
│   ├── Dockerfile             # 多阶段：前端构建 → Go 构建 → 运行镜像
│   ├── docker-compose.yml
│   ├── s6/                    # init-config / kernel / manager 服务定义
│   └── host-setup.sh          # 宿主机准备：转发、53 端口、目录属主、nftables 检查
└── test/
    ├── golden/                # 渲染快照（每个内核一套）
    └── e2e/                   # Playwright 端到端
```

> 当前仓库只有 `web/` 和文档。

---

## 3. 技术栈与版本

| 部分 | 选型 | 版本要求 |
|---|---|---|
| 内核 | mihomo（默认）、sing-box 官方版 | 固定版本号（如 mihomo v1.19.x、sing-box v1.12.x），镜像内放二进制并校验 sha256 |
| 进程监管 | s6-overlay v3 | — |
| 管理服务 | Go | 1.24+；**禁止 CGO**（需交叉编译 darwin） |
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

// internal/controller
type KernelController interface {
    Status(ctx context.Context) (KernelStatus, error)
    Reload(ctx context.Context) error             // s6-svc -h
    Restart(ctx context.Context) error            // s6-svc -r
    Switch(ctx context.Context, k KernelName) error // 写 kernel.active + Restart
}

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

-- 订阅预检暂存（应用时写入 provider 缓存，丢弃时删除）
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
  last_source        TEXT                      -- lan | public
);

CREATE TABLE settings (                       -- 公网访问、管理密码哈希、内核 secret 等键值
  key   TEXT PRIMARY KEY,
  value TEXT NOT NULL
);

CREATE TABLE ban_list (                       -- 订阅端口的临时封禁
  ip         TEXT PRIMARY KEY,
  until      INTEGER NOT NULL,
  fail_count INTEGER NOT NULL
);
```

- 工作副本以整份 JSON 存储，结构定义以 Go 的 `model.Snapshot` 为准（与前端 `web/src/types.ts` 保持一致）。
- 数据库文件权限 600；备份 = 拷贝单个文件（M4 提供导出）。
- schema 变更用递增的迁移脚本（`internal/store/migrations/NNN_xxx.sql`），启动时自动执行。

---

## 6. API 约定

- 所有接口 JSON；前缀 `/api`；登录后用 HttpOnly 会话 Cookie。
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
| 423 | locked | 正在应用中 |
| 429 | rate_limited | 订阅端口限流（封禁期间统一返回 404） |

- **应用进度**：`POST /api/apply` 返回 `text/event-stream`，逐步推送 `Event`，最后一条包含结果（版本号、错误或提示）。前端 `ApplyDialog` 按事件更新步骤。
- 接口清单见设计文档附录 A。前端 `web/src/api/index.ts` 的函数签名就是接口契约，正式实现时保持函数签名不变，只替换内部实现。

---

## 7. 前端

### 7.1 结构（`web/src`）

| 目录 / 文件 | 说明 |
|---|---|
| `api/index.ts` | 配置相关接口（当前为 mock 实现，正式开发替换为 fetch） |
| `api/runtime.ts` | 运行时接口（当前用定时器模拟 WebSocket） |
| `mock/` | demo 专用：`db.ts`（localStorage）、`seed.ts`（演示数据）、`render.ts`（双内核渲染、校验、差异）、`inline.ts`（手动规则集）、`match.ts`（命中模拟）。正式开发后删除，`render.ts` / `inline.ts` 的逻辑迁移到 Go |
| `stores/config.ts` | 全局状态：工作副本、版本、未应用修改、应用弹窗、错误高亮、当前内核、主题 |
| `components/` | 布局、状态栏、应用弹窗、差异列表、Logo、YAML 编辑器、流量图、目标选择 / 标签 |
| `views/` | 每个页面一个文件 |
| `types.ts` | 实体类型，与后端 `model.Snapshot` 保持一致 |
| `styles.css` | 全局样式与主色变量（`--el-color-primary*`） |

### 7.2 demo 转正式

1. `api/index.ts`、`api/runtime.ts` 的函数改为调用真实接口，签名不变；运行时数据改为经 `/kernel/*` 的 WebSocket。
2. 删除 `mock/`，渲染预览改用 `GET /api/preview`，校验错误来自后端。
3. 规则命中测试、出口探测、公网可达检测改为真实接口。
4. 登录改为会话 Cookie；接口基础地址由运行环境注入（桌面端需要）。

### 7.3 本地运行 demo

```bash
cd web
npm install
npm run dev          # http://127.0.0.1:5173，密码 admin
npm run typecheck    # vue-tsc --noEmit
npm run build
```

演示数据存于浏览器 localStorage（key 前缀 `junction-`），右上角菜单“重置演示数据”可恢复。数据结构变化时提升 `mock/db.ts` 里的存储版本号。

---

## 8. 构建与部署

### 8.1 镜像（`deploy/Dockerfile`）

1. **web 阶段**：`node` 镜像，`npm ci && npm run build`。
2. **go 阶段**：拷贝前端产物到 `internal/webui/dist`，`CGO_ENABLED=0 go build -o /out/junction ./cmd/junction`。
3. **运行阶段**：轻量基础镜像 + s6-overlay + 固定版本的 mihomo、sing-box 二进制（校验 sha256）+ `junction`；创建 uid/gid 10010；s6 服务定义见下。

### 8.2 s6 服务

| 服务 | 类型 | 内容 |
|---|---|---|
| `init-config` | oneshot | `s6-setuidgid 10010 junction init` |
| `kernel` | longrun | 读 `/data/kernel.active`；exec `mihomo -d /data/mihomo` 或 `sing-box run -c /data/singbox/config.json` |
| `manager` | longrun | `s6-setuidgid 10010 junction serve`；依赖 `init-config` |

`kernel` 的 supervise 控制文件对 10010 组开放写权限，manager 通过 `s6-svc -h / -r` 控制内核。

### 8.3 环境变量

| 变量 | 默认 | 说明 |
|---|---|---|
| `LISTEN_ADDR` | 必填 | 管理端口，只绑局域网地址 |
| `PUBLIC_LISTEN_ADDR` | 空 | 订阅端口；空则不监听 |
| `KERNEL_API` | `http://127.0.0.1:9090` | 内核 Clash 兼容 API |
| `DATA_DIR` | `/data` | 数据根目录 |
| `MIHOMO_BIN` / `SINGBOX_BIN` | 镜像内路径 | 校验用二进制 |

### 8.4 宿主机脚本 `host-setup.sh`

检查并设置 `net.ipv4.ip_forward=1`；关闭 systemd-resolved stub 监听；创建 `./data` 并改属主 10010；检查 nftables 和 `/dev/net/tun`；打印设备接入说明。

---

## 9. 测试策略

| 层次 | 内容 | 工具 |
|---|---|---|
| 单元测试 | 结构检查、手动规则集解析与翻译、深度合并、哈希、差异、打码、token 与限流 | `go test` |
| 渲染快照 | 一组固定快照分别渲染为 mihomo / sing-box / 客户端模式，与 `test/golden/` 比对 | `go test` + golden 文件 |
| 内核校验 | golden 渲染结果交给真实的 `mihomo -t`、`sing-box check` | CI 中下载固定版本二进制 |
| 集成测试 | 在容器里起真实 mihomo（不开 TUN），跑应用、回滚、订阅预检、白名单、订阅端口隔离 | docker + `go test -tags integration` |
| 端到端 | 页面流程：新增规则 → 应用失败定位 → 修正应用；订阅预检；出口探测；切换内核；手动规则集；导出与公网访问 | Playwright（`test/e2e/`，由 demo 阶段的脚本迁移而来） |
| 验收 | 设计文档第 19 节清单，在目标小主机上手动执行 | — |

**改动前端后的最低验证**：`npm run typecheck` 通过；相关页面用 Playwright 截图检查，没有控制台错误。

---

## 10. 里程碑任务拆解

### M0 实测（1～2 天，需要小主机）

- [ ] 记录小主机型号、系统、CPU 架构、内核版本，确认 nftables 和 `/dev/net/tun`
- [ ] 固定 mihomo、sing-box 版本
- [ ] T1 热加载停顿与丢连接（provider 缓存新 / 旧）
- [ ] T2 `tun` 段不变时热加载是否重建网卡
- [ ] T3 `exclude-uid` 在 host 网络 + s6 下是否生效
- [ ] T4 `store-selected` 在热加载 / 重启后保留选择
- [ ] T5 `-t` 指向共享目录时 geo 加载与下载
- [ ] T6 需要重启才生效的字段清单
- [ ] T7 sing-box SIGHUP 重载中断时长
- [ ] 把结论写回设计文档第 4、17 节，必要时新增决策记录

### M1 最小可用（2～3 周）

- [ ] 仓库骨架、`config`、迁移、`store`
- [ ] `model`：快照、规范化哈希、差异
- [ ] `check`：结构检查（引用、MATCH、正则、原始覆盖越界、DNS）
- [ ] `kernel` 接口 + `mihomo` 适配器：渲染（行号映射）、`-t` 校验与错误回填、热加载
- [ ] `controller`（s6）、`dialer`（Linux）
- [ ] `apply`：锁、步骤事件、超时重试、失败恢复
- [ ] `/api`：登录、state、rules、diff、discard、apply（SSE）、validate、preview
- [ ] `/kernel/*` 白名单反代（含 WebSocket）+ 托管 zashboard
- [ ] 前端规则页、状态栏、应用弹窗接真实接口
- [ ] Dockerfile、s6、compose、`host-setup.sh`；`init-config` 首次初始化
- [ ] 在小主机上以旁路由 + TUN 跑通，验收第 19 节相关项

### M2 配置编辑（1～2 周）

- [ ] 分组、订阅（预检、暂存、viaGroup、节点数核对）、规则集（远程 + 手动）
- [ ] 通用设置（含 DNS 防泄漏、国内真实 IP）+ mihomo 原始覆盖
- [ ] 历史与回滚
- [ ] 对应前端页面接真实接口；e2e 覆盖

### M3 运行时与工具（1～2 周）

- [ ] 概览、代理、连接、运行规则、日志、设置接真实接口，撤掉 zashboard
- [ ] 出口地区探测（mihomo adapter 直连拨号）与地区分组
- [ ] 规则命中测试（CONNECT + /connections）
- [ ] 高级页（预览、原始覆盖）

### M4 运维（数天）

- [ ] 看门狗（内核无响应检测与告警）
- [ ] 备份导出 / 导入（数据库文件）

### M5 macOS 桌面客户端（4～6 周）

- [ ] Tauri 壳、sidecar、token 认证
- [ ] 子进程 KernelController、绑定物理网卡的 DirectDialer
- [ ] 系统代理开关与恢复、特权 helper（TUN）
- [ ] 签名公证、自动更新、托盘菜单

### M6 sing-box（2～3 周）

- [ ] sing-box 适配器：渲染、`check`、SIGHUP 重载、白名单
- [ ] 节点转换（协议映射表）与管理服务定时拉订阅、空闲时段重载
- [ ] 能力声明、前端置灰、切换内核流程
- [ ] golden + 真实 `sing-box check`

### M7 导出与公网访问（3～5 天）

- [ ] 客户端模式渲染、导出链接管理、二维码
- [ ] 订阅端口：独立监听、只有 `/sub/:token`、可信代理、限流、封禁、访问记录
- [ ] 反向代理配置示例生成、公网可达检测
- [ ] e2e + 安全测试（隔离、伪造 XFF、爆破）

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
