# 构建与部署

两种部署模式（docker / native）使用同一个 `junction` 二进制和同一套数据目录结构，差别只在监管者和 `KernelController` 的实现。管理服务启动时由 `CONTROLLER` 环境变量选择实现（`s6` / `systemd`），不做自动探测。

## 镜像（`deploy/docker/Dockerfile`）

在仓库根目录构建：`docker build -f deploy/docker/Dockerfile .`（`--build-arg VERSION=` 写进版本号）。前两个阶段跑在构建平台上（交叉编译），运行阶段只有 COPY，多架构构建不需要 QEMU。

1. **web 阶段**：`node:22`，`npm ci && npx vite build`。
2. **build 阶段**：`golang`，拷贝前端产物到 `internal/webui/dist`，按 `TARGETARCH` 交叉编译 `junction`；`scripts/fetch-kernels.sh` 下载并校验默认版本的 mihomo、sing-box，放到 `/opt/junction/kernels/<内核>/<版本>/`；下载 s6-overlay（版本和 sha256 写在 Dockerfile 里）；带上 CA 证书和时区数据。
3. **运行阶段**：`alpine` + 上面的产物 + `deploy/docker/rootfs`。不建用户，管理服务以数字 uid/gid 10010 运行。环境变量的镜像默认值见 8.5（`CONTROLLER=s6`、`TUN_SUPPORTED=false` 等）；`S6_KEEP_ENV=1` 让各服务看到容器环境变量，`S6_BEHAVIOUR_IF_STAGE2_FAILS=2` 让初始化失败时容器退出。

## s6 服务（`deploy/docker/rootfs/etc/s6-overlay/`，决策 D48）

| 服务 | 类型 | 内容 |
|---|---|---|
| `init-config` | oneshot，root（`scripts/init-config`） | 把数据目录属主改为 10010（`/data/kernels` 除外）；`/data/kernels/<内核>/current` 不存在时放入镜像自带的版本；`/data/kernels` 改回 root、去掉组和其他人的写权限；建报告目录；`s6-svperms -G :10010` 开放 `kernel`、`kernel-update` 的控制权；建属 10010 的请求目录 `kernel-update/request`；有 `JUNCTION_ADMIN_PASSWORD` 时设密码；最后以 10010 执行 `junction init` |
| `kernel` | longrun，root | 执行 `kernel-run`；finish 脚本把异常退出（退出码非 0，或被 SIGTERM 以外的信号杀死）的次数写进服务目录的 `restarts` |
| `manager` | longrun，`s6-applyuidgid -u 10010 -g 10010 -G 10010` | `junction serve`；依赖 `init-config` |
| `kernel-update` | longrun，root，不在 user bundle 里 | 读取并删除 `request/instance`，只接受 `[A-Za-z0-9._-]`，执行 `junction kernel-update <实例>` |

`KernelController` 的 s6 实现（`internal/controller/s6.go`）：`Reload` = `s6-svc -h`；`Restart` = 内核在运行时 `s6-svc -r`，否则 `s6-svc -u`，并像 systemd 一样等新进程起来才返回（最多 60 秒）；`Status` 读 `s6-svstat -o up,wantedup,pid,exitcode,signum` 和 `restarts`；`Update` 写请求文件 → `s6-svc -o kernel-update` → 等请求被取走、服务停下（30 秒没取走或超时则 `s6-svc -d`），结果读报告。

## native 模式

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

**macOS 桌面版**（M5，决策 D53、D54）：`make web && scripts/package-desktop.sh <arm64|amd64> <版本> <输出目录>`，只能在 Mac 上运行（需要 Rust 和 Node），产出 ad-hoc 签名的 `junction-<版本>-macos-<架构>.dmg`；版本号打包时经 `tauri build --config` 注入，仓库里保持 `0.0.0`。App 内带 `bin/junction`（内嵌前端）和固定版本的 `bin/mihomo`。CI 的 `package-desktop` 任务在 macOS runner 上用同一脚本打 arm64、amd64 两个 `.dmg`，随发行包挂到 Release（D62）。

| 位置 | 内容 |
|---|---|
| `~/Library/Application Support/Junction/` | 用户数据目录（数据库、内核配置、订阅缓存、`junction.log`），结构与 native 相同 |
| `/Library/PrivilegedHelperTools/com.jinglu99.junction.helper` | helper（`junction` 的副本，root 所有） |
| `/Library/LaunchDaemons/com.jinglu99.junction.helper.plist` | launchd 守护进程定义 |
| `/Library/Application Support/Junction/` | root 所有：内核副本、内核运行目录 `mihomo/`（配置副本、`cache.db`、geo 数据库）、helper 状态与 `helper.log` |
| `/var/run/com.jinglu99.junction.helper.sock` | helper 的 socket，只接受安装时登记的 uid 和 root |

启动流程：壳运行 `junction init` → 比对 helper 报告的 sha256 与 App 内二进制，不一致就经 `osascript` 管理员授权执行 `junction helper install` → 拉起 `junction serve`（`127.0.0.1` 随机端口、随机 token）→ 窗口打开 `/api/desktop/session?token=…` 换会话。管理服务异常退出时壳重新拉起（一分钟内超过 5 次放弃并直接让 helper 关代理）；壳消失时管理服务两秒内自行退出，内核和系统代理不受影响。

## 分支与发布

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

## 环境变量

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

## 宿主机准备

native 模式需要：`net.ipv4.ip_forward=1`；关闭 systemd-resolved stub 监听；数据目录属主为服务用户；检查 nftables 和 `/dev/net/tun`。由 `install.sh` 完成并记录原值以便卸载恢复。docker 模式不建 TUN（D43），不改宿主机设置，数据目录属主由容器的 `init-config` 处理（D48）。

**exclude-uid**：管理服务渲染配置时自动把自身运行的 uid（`os.Getuid()`）加入 TUN 的 `exclude-uid`，两种模式都不需要手动配置。
