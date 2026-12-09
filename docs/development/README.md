# 开发文档

本页是仓库结构和技术栈。其余内容：

| 文件 | 内容 |
|---|---|
| [backend.md](backend.md) | 后端关键接口 |
| [database.md](database.md) | 数据库表结构 |
| [api-conventions.md](api-conventions.md) | API 约定 |
| [frontend.md](frontend.md) | 前端结构、本地运行、demo 中的简化 |
| [build-deploy.md](build-deploy.md) | 镜像、s6、native、分支与发布、环境变量 |
| [testing.md](testing.md) | 测试分层、完成标准、测试替身、端到端测试 |

迭代与任务清单在 [里程碑](../milestones/README.md)。

## 仓库结构（目标）

```
junction/
├── AGENTS.md                  # 设计与开发规范（必读）
├── docs/
│   ├── README.md              # 文档索引
│   ├── design/                # 设计文档
│   ├── development/           # 开发文档（本目录）
│   ├── milestones/            # 里程碑与任务
│   ├── decisions/             # 决策记录
│   ├── progress/              # 开发进度与日志
│   ├── specs/  plans/         # 专题设计与实施计划
│   └── images/                # 截图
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

## 技术栈与版本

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
