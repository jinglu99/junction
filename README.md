# Junction

自建的代理管理服务。跑在家里的 Linux 小主机上作**旁路由**，用 mihomo（默认）或 sing-box 做透明代理；在网页上管理订阅、分组、规则，并能把同一套配置导出给出门在外的设备。

**不写代理内核，只写管理层。**

> 当前状态：M1～M4、M7、M8 已完成，可以用 native 或 docker 部署；M5（macOS 桌面客户端）已完成本机实测，`.dmg` 随版本自动发布；M9（入站）进行中；M6（sing-box 适配器）、M10 未开始。进度见 [`docs/progress/`](docs/progress/README.md)。

![规则页：表单编辑、拖动排序、命中测试](docs/images/screenshot-rules.png)

| 代理：分组选择与测速 | 分组（深色主题） |
|---|---|
| ![代理页](docs/images/screenshot-proxies.png) | ![分组页](docs/images/screenshot-groups-dark.png) |

<sub>截图来自本地测试环境，节点和订阅均为假数据。</sub>

## 为什么用 Junction

和 OpenClash、ShellCrash 这类“生成配置文件 → 启动内核”的方案，或 Clash Verge Rev 等以 profile 文件为中心的客户端相比，Junction 的出发点是**长期维护一套自己的分流规则，并且不怕改坏**：

- **改错了也不断网**：所有修改先进草稿，应用前用内核校验，失败时运行中的配置原样不动，错误定位到具体哪条规则或哪张卡片并标红；改坏了还能从版本历史一键回滚。
- **改配置、更新订阅都不重启内核**：节点放在 provider 里，改规则、分组、DNS 走热加载，已建立的连接和透明代理设备都不受影响。
- **规则是你自己的**：订阅只提供节点，分组和规则在网页上用表单编辑、拖动排序，不会被机场下发的配置覆盖；改名时引用自动跟着改，不用手写 YAML。
- **订阅坏了提前知道**：新填的订阅先预检，拉不到、是网页或 0 个节点都不让保存；应用后核对节点数，异常时提示并给出回滚。
- **好用的小工具**：节点名看不出地区时，实际拨号探测出口国家并自动生成地区分组；规则命中测试直接告诉你某个网站走哪条规则；分组流量统计按天累计。
- **一套配置，家里出门都能用**：导出给手机、电脑上的 mihomo 客户端，可以经独立的订阅端口在外同步；也可以开入站，出门时连回家里上网。
- **管理层挂了不影响上网**：内核由 systemd / s6 独立监管，管理服务崩溃、升级都不断代理；看门狗发现内核无响应时告警，可选自动重启。
- **内核更新有兜底**：只从官方仓库下载并校验 sha256，用新版本先校验当前配置，起不来自动切回旧版本；可以只在夜里空闲时自动更新。
- **安全默认**：管理界面只在局域网；订阅地址、密钥在日志、历史、接口里一律打码；内核接口按白名单放行，secret 不下发给浏览器；管理服务以非 root 用户运行。
- **不挑设备**：普通 x86 小主机、NAS、树莓派都能装，不需要刷 OpenWrt；native 一键安装，也可以用 docker。

代价是上手比“粘贴订阅链接就能用”的客户端多几步：刚装好时全部直连，分组和规则要自己搭（常用规则集地址已预置）。规则模板和首次使用向导在规划中（M10）。

## 特性

- **订阅自动更新不重启内核**：节点放在 provider 里热更新，DNS 和已有连接不中断。
- **草稿 → 应用 → 生效**：编辑只改草稿，应用前先渲染并用内核校验；校验失败不影响运行中的配置，错误定位到具体条目。
- **版本历史**：每次应用都留版本，可查看差异、一键回滚。
- **透明代理**：局域网设备把网关和 DNS 指向小主机即可，无需安装任何东西；带 DNS 防泄漏（native 部署）。
- **运行时页面**：概览、代理、连接、日志、规则命中测试、出口地区探测与地区分组。
- **配置导出**：导出 Clash 配置，可通过独立的订阅端口（`/sub/:token`）同步到外出设备；订阅端口带限流与封禁，可在页面上开关公网访问；每个导出链接可选上网方式（订阅节点 / 经家里）和独立规则。
- **入站**：开 Shadowsocks 2022 入站，生成分享链接和二维码，出门的设备经家里上网，每个入站可选出口（VLESS Reality 开发中）。
- **手动订阅**：没有订阅地址时直接粘贴节点（分享链接、Clash YAML、base64）。
- **分组流量统计**：后台按天累计每个分组的流量，概览页查看今天 / 近 7 天 / 近 30 天。
- **看门狗与备份**：内核无响应时页面告警，可选自动重启；配置可导出 / 导入备份。
- **内核在线更新**：从官方仓库下载、校验 sha256、用新版本校验配置，失败自动切回；可每天检查、在空闲时段自动更新。
- **两种部署方式**：native（systemd）和 docker（s6），数据目录结构相同，可直接迁移。
- **macOS 桌面版（M5）**：同一套界面在 Mac 本机运行内核，支持 TUN 和系统代理、托盘菜单、开机自启；只自用，不签名公证。
- **双内核（规划，M6）**：同一份结构化配置渲染给 mihomo 或 sing-box；当前只实现了 mihomo。

## 部署

发行包和 docker 镜像由 CI 自动发布：`main` 发正式版（如 `v0.1.0`），`pre-release` 发测试版（如 `v0.2.0-rc.1`）。支持 linux/amd64、arm64、armv7。

### native（推荐，支持透明代理）

需要 systemd。下载 [`deploy/native/install.sh`](deploy/native/install.sh) 后以 root 运行：

```bash
sudo ./install.sh --lan-ip 192.168.1.10            # 安装最新正式版，按提示输入管理密码
sudo ./install.sh --version v0.2.0-rc.1            # 安装指定版本（包括测试版）
sudo ./install.sh --package junction-v0.1.0-linux-amd64.tar.gz   # 用本地发行包
```

- 安装完成后打开 `http://<局域网地址>:8080` 登录。
- 已安装时再次运行就是升级：只替换程序，保留数据和配置，不重启内核。
- 非交互安装用环境变量 `JUNCTION_ADMIN_PASSWORD` 传管理密码；以后改密码运行 `junction password`。
- 卸载：`sudo deploy/native/uninstall.sh`，默认保留数据，加 `--purge` 一并删除。
- 安装脚本会开启 `ip_forward`、关闭 systemd-resolved 的 53 端口监听，卸载时恢复原值。

局域网设备把**网关和 DNS** 都设成小主机的地址，在网页上开启 TUN 并应用即可走透明代理。

### docker（只提供代理端口，不支持 TUN）

镜像 `ghcr.io/jinglu99/junction` 目前是私有的，拉取前先用带 `read:packages` 权限的 classic token 登录：

```bash
docker login ghcr.io
cd deploy/docker
LAN_IP=192.168.1.10 JUNCTION_ADMIN_PASSWORD='管理密码' docker compose up -d
```

- 管理页面在 `http://<LAN_IP>:8080`，代理端口（HTTP / SOCKS 混合）是 `7890`。
- 正式版用 `:latest`，测试版改用 `:pre-release`（见 [`docker-compose.yml`](deploy/docker/docker-compose.yml)）。
- 数据在 `./data`，和 native 的 `/var/lib/junction` 结构相同。

环境变量（监听地址、数据目录、内核路径等）见[构建与部署 › 环境变量](docs/development/build-deploy.md)。

### macOS 桌面版

到 [Releases](https://github.com/jinglu99/junction/releases) 下载 `junction-<版本>-macos-arm64.dmg`（Apple Silicon）或 `-macos-amd64.dmg`（Intel）。也可以在 Mac 上本地打包：

```bash
make web
scripts/package-desktop.sh arm64 v0.0.0-dev ./out   # Intel 机型用 amd64
```

没有开发者证书，只做 ad-hoc 签名：首次打开要在 Finder 里右键 → 打开；首次启动（以及系统组件有变化的升级后）会要求输入管理员密码安装系统组件。

## 架构

```
浏览器 ──► 管理服务（:8080，仅局域网）──内核适配器──► mihomo（sing-box 规划中）
              ├ 配置编辑 API、渲染 / 校验 / 应用 / 版本
              ├ /kernel/* 反代内核 API（白名单）
              ├ 订阅端口（只有 /sub/:token，可选开启）
              └ SQLite（配置的唯一来源）
```

内核和管理服务是两个独立的被监管服务（systemd 或 s6），管理服务挂了不影响代理。详见 [设计文档 › 总体架构](docs/design/README.md)。

## 开发

需要 Go 1.26+、Node.js 22。

```bash
make kernels && make build                       # 下载内核到 .cache/kernels，构建前端并编译 .cache/junction
MIHOMO_BIN=$PWD/.cache/kernels/mihomo JUNCTION_BIN=$PWD/.cache/junction \
  E2E_PORT=8080 go run ./test/e2e/harness/cmd/e2e-env   # 本地环境：http://127.0.0.1:8080，密码 e2e-password
cd web && npm install && npm run dev             # 前端热更新：http://127.0.0.1:5173，接口转发到 8080
```

测试：

```bash
go test -race ./...                              # 单元测试
go test -tags integration ./...                  # 集成测试（真实内核）
cd web && npm run typecheck && npm run test      # 前端类型检查与单元测试
make e2e                                         # 端到端测试（接口 + Playwright）
```

开发流程、分支模型和完成标准见 [`AGENTS.md`](AGENTS.md)。

## 目录

| 位置 | 内容 |
|---|---|
| `cmd/junction/` | 管理服务入口（`serve`、`init`、`password`、`kernel-update`、`version` 子命令） |
| `internal/` | 后端各模块：数据模型、存储、检查、渲染与校验、应用流程、接口、订阅、导出、看门狗、内核更新等 |
| `web/` | 前端（Vue 3 + TypeScript + Element Plus），构建后内嵌进 `junction` |
| `deploy/native/` | 安装 / 卸载脚本、systemd unit、polkit / sudoers 规则 |
| `deploy/docker/` | Dockerfile、s6 服务、compose 示例 |
| `deploy/kernels.lock` | 默认内核版本及 sha256 |
| `scripts/` | 下载内核、打包、版本号计算、同步 `pre-release` |
| `test/e2e/` | 端到端测试（假服务器 harness、Playwright 用例） |
| `docs/` | 设计、开发、决策、进度文档 |
| `.github/workflows/` | CI 与自动发版 |

## 文档

文档入口是 [`docs/README.md`](docs/README.md)，按主题分目录：

- [设计](docs/design/README.md)：做什么、为什么这样做
- [开发](docs/development/README.md)：结构、接口、表结构、构建、测试
- [里程碑](docs/milestones/README.md)：各里程碑的迭代与任务清单
- [决策记录](docs/decisions/README.md)：已定、已取代、暂缓与未决的决定
- [开发进度](docs/progress/README.md)：当前阶段与进度日志
- [开发规范](AGENTS.md)：设计红线、代码规范、迭代与测试、分支流程

## 路线图

| 里程碑 | 内容 | 状态 |
|---|---|---|
| M0 | 界面 demo | 已完成 |
| M1 | 最小可用（native 部署） | 已完成 |
| M2 | 配置编辑：分组、订阅、规则集、DNS、历史 | 已完成 |
| M3 | 运行时页面、出口探测、命中测试、高级页 | 已完成 |
| M4 | 看门狗、备份导出 / 导入、内核在线更新 | 已完成 |
| M5 | macOS 桌面客户端 | 本机实测通过，`.dmg` 随版本发布 |
| M6 | sing-box 适配器与内核切换 | 未开始 |
| M7 | Clash 配置导出与公网访问 | 已完成 |
| M8 | docker 部署（不支持 TUN） | 已完成 |
| M9 | 入站：Shadowsocks 2022、VLESS Reality | 进行中 |
| M10 | 旁路由能力补齐与体验增强（设备分流、IPv6、规则模板等） | 规划中 |
