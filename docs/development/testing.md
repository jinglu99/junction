# 测试策略

| 层次 | 内容 | 工具 |
|---|---|---|
| 单元测试（后端） | 结构检查、手动规则集解析与翻译、深度合并、哈希、差异、打码、token 与限流、应用流程（假内核）、API（`httptest`） | `go test -race`；核心包覆盖率 ≥ 80% |
| 单元测试（前端） | 接口层数据转换、状态管理（保存、409 处理、自动应用）、工具函数、手动规则集解析 | Vitest |
| 渲染快照 | 一组固定快照分别渲染为 mihomo / sing-box / 客户端模式，与 `test/golden/` 比对 | `go test` + golden 文件 |
| 内核校验 | golden 渲染结果交给真实的 `mihomo -t`、`sing-box check` | CI 中用 `scripts/fetch-kernels.sh` 下载默认版本 |
| 集成测试 | 直接启动真实 mihomo 二进制（不开 TUN、临时数据目录），跑应用、回滚、订阅预检、白名单、订阅端口隔离；不依赖 docker | `go test -tags integration` |
| 部署测试 | native：在 Debian 12 / Ubuntu 24.04 虚拟机（amd64）和 arm64 设备上安装、升级、卸载；验证 polkit 权限边界和 sudoers 退路。docker：`test/system/docker.sh`（CI），含 docker ↔ native 数据目录迁移 | 虚拟机 + 脚本；docker 在 CI |
| 端到端 | 页面级、接口与流量级、系统级三层，见 9.3 | Playwright、`go test -tags e2e`、系统脚本 |
| 验收 | [验收测试清单](../design/acceptance.md)清单，在本地（Linux 虚拟机或容器）执行；目标小主机上复验可选 | — |

**改动前端后的最低验证**：`npm run typecheck`、`npm run test` 通过；相关页面用 Playwright 截图检查，没有控制台错误。

**按平台或架构分文件的代码要交叉编译一遍**：测试都跑在 amd64（本机是 arm64）上，`GOARCH=arm` 专属的文件只有在交叉编译时才会被编译。发行包的三个架构是 `GOOS=linux GOARCH=amd64`、`GOARCH=arm64`、`GOARCH=arm GOARM=7`，改了这类文件（或用到 `runtime.GOARM` 之类按架构才有的常量）后先 `CGO_ENABLED=0 go build ./...` 三个都过一遍再推送。

**集成测试等内核就绪**：内核的 API 先于配置应用完成就能应答，只等 API 就发请求会偶发失败。启动真实内核的测试用 `startKernel`（`internal/kernel/mihomo/reload_integration_test.go`），它经代理端口实际转发成功才算就绪；挑端口用 `freePort`（TCP 和 UDP 都空闲）。

## 迭代完成标准

每个迭代都必须满足（详见 `AGENTS.md` 第 6 节）：

1. 新增和修改的代码有单元测试；核心逻辑包行覆盖率 ≥ 80%。
2. 全量回归：`go test -race ./...`、`npm run typecheck`、`npm run test` 全部通过。
3. 有用户可见变化的迭代新增或更新端到端用例；**完整**端到端测试（`make e2e`）通过；涉及内核交互的集成测试通过。
4. `progress/log.md` 记录测试结果和覆盖率，`milestones/` 里勾选任务。

## 测试替身

| 依赖 | 单元测试中的替身 |
|---|---|
| 内核 API（热加载、provider、connections） | `httptest.Server` 模拟 Clash API |
| `KernelController` | 记录调用的假实现，可设定返回错误 |
| `DirectDialer` / 订阅下载 | `httptest.Server` + 注入的 dialer |
| 内核校验（`mihomo -t`） | 单元测试用假的校验函数；真实校验放集成测试 |
| 时间、随机数（token） | 可注入的时钟和随机源 |
| SQLite | 每个测试用临时目录里的新数据库 |

## 端到端测试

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
- 结果记录到 `progress/log.md` 对应里程碑的日志里。
