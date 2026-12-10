# 待实测项与实测结论

**需在本地、固定内核版本上实测**（Linux 专属行为用本地 Linux 虚拟机或容器；随对应迭代进行，见[里程碑任务](../milestones/README.md)；决策 D31）

| # | 事项 | 影响 |
|---|---|---|
| T1 | 热加载的停顿时长与是否丢连接（provider 缓存新 / 旧两种情况） | R1 / R2 验收标准 |
| T2 | `tun` 段不变时热加载是否重建 TUN 网卡 | 透明代理设备是否在改规则时断网 |
| T3 | `exclude-uid` 在 native + systemd 下是否生效（docker 不建 TUN，无需验证，D43） | 预检直连语义、出口探测正确性 |
| T4 | `profile.store-selected` 在热加载和重启后是否保留选择 | 选择保持 |
| T5 | `-t` 指向共享目录时 geo 数据库的加载与下载行为 | 校验可靠性 |
| T6 | 哪些字段热加载不生效、需要重启 | “需重启”字段清单 |
| T7 | sing-box SIGHUP 重载的中断时长 | sing-box 下的体验说明 |
| T8 | native 模式下 polkit 授权的 D-Bus 控制（reload / restart）在目标发行版上可用；无 polkit 时 sudoers 退路可用 | 管理服务能否控制内核 |
| T9 | macOS 桌面版（M5-I1）：`IP_BOUND_IF` 绑定物理网卡能否绕开 TUN（TCP + DNS）；TUN 开关 / 内核被杀后路由与 DNS 是否恢复；休眠唤醒、切换 Wi-Fi 后 TUN 与系统代理是否正常 | 预检、出口探测、规则集下载在开 TUN 时是否走直连；出门使用的可靠性 |
| T10 | macOS 桌面版装机流程：首次安装 helper 的管理员授权、App 升级后重新安装、卸载后系统代理恢复、强制结束 App / 管理服务 / 内核后的表现 | 发版前手动实测清单 |

**实测结论**（本地，mihomo v1.19.34 darwin/arm64，2026-12-02）

- **T5**：`-t` 发现 geo 数据库缺失时会自动下载到 `-d` 指定的目录（GEOIP → `geoip.metadb` 约 8.5 MB，GEOSITE → `GeoSite.dat`，各约 2 秒），之后复用；`-d` 指向内核的共享数据目录即可让校验与运行共用数据库。下载失败时报 `rules[i] [...] error: can't download ...`，翻译为“geo 数据库缺失”并提示配置 `geox-url` 镜像。下载可能卡住，调用 `-t` 必须带超时。
- **`-t` 的盲区**（必须靠保存时的结构检查拦截）：分组 `filter` / `exclude-filter` 写了非法正则（regexp2 语法）时 `-t` 直接 panic（退出码 2），热加载时是否会让运行中的内核崩溃需实测（M1-I7）；手动规则集的非法条目只报 warning、仍然通过；classical 规则集用 `mrs` 格式能通过；订阅的拉取分组（`proxy`）不存在能通过。
- `proxy group[i]` 报错里的序号不一定是分组在配置里的位置，按名称定位。
- **T1**：不开 TUN、没有订阅时，`PUT /configs` 耗时约 2 ms，经代理建立的长连接在热加载后仍可用。新增订阅时：缓存文件已写好，热加载 12 ms；没有缓存，内核在热加载过程中同步拉取订阅，耗时等于订阅服务器的响应时间（测试中 2 s），这段时间隧道暂停、新连接全部被拒——所以应用前必须先把预检内容写进订阅缓存（write-cache），`TestHotReloadProviderCache` 持续验证这一行为。
- **T4**：`profile.store-selected: true` 下，手动选择的节点在热加载和重启进程后都保留（选择存于 `-d` 目录的 `cache.db`）。
- **T6（部分）**：`mixed-port` 经热加载生效（新端口监听、旧端口关闭）；TUN 相关字段待在 Linux 上开 TUN 后实测。
- **分组非法正则经热加载**：`PUT /configs` 连接被断开（EOF），内核进程不退出，仍按旧配置正常转发；仍需靠保存时的检查拦截，避免出现“热加载失败”。
- **T2**（测试机 Ubuntu 24.04，mihomo v1.19.34 linux/amd64，`test/system/tun-reload.sh`）：`tun` 段不变时热加载**不重建** TUN 网卡（ifindex 不变）；改了 TUN 字段（如 MTU）会重建网卡（ifindex 变化，新设置生效）。所以只改规则、分组、DNS 时透明代理设备不会因网卡重建断网；改 TUN 设置时页面应提示“会短暂断网”。
- **热加载期间拒绝新连接**（mihomo v1.19.34 源码 `hub/executor.ApplyConfig` + 本地实测）：热加载从开始到 provider 加载完成，隧道处于暂停状态，**这期间新建的 TCP 连接被直接关闭、UDP 包被丢弃**；已建立的连接不受影响。本地无订阅时每次热加载 3～4 ms，连续应用 20 次规则修改：已建立的长连接零失败，每 10 ms 一次的新连接请求有 0～4 次失败。影响：①“改规则不中断”只对已建立的连接成立，验收按此执行；②provider 缓存缺失时 `loadProvider` 会在暂停期间联网下载，窗口会变长到秒级，所以应用前必须先写好订阅缓存（write-cache 步骤，M2）；③“保存即应用”的防抖不能去掉。
- **T8**（测试机 Ubuntu 24.04，polkit 124，`test/system/native-install.sh`）：polkit 规则下 junction 用户可以重载 / 重启 `junction-kernel.service`，不能操作 cron、ssh 等其他服务；只装 sudoers 时 `sudo -n systemctl reload junction-kernel.service` 可用、其他服务被拒。
- **T3**（测试机 Ubuntu 24.04，mihomo v1.19.34，TUN system 栈 + auto-route + auto-redirect）：渲染时自动加入的管理服务 uid 生效——root、nobody 访问被规则拒绝的地址失败，junction 用户直连成功。
- **TUN 开关经热加载生效**：`tun.enable` 由 false 改 true 时热加载即建立网卡和路由，改回 false 时网卡和路由删除，内核不重启（T6 部分）。
- **局域网设备与 docker**：小主机上装了 docker 时 iptables 的 FORWARD 默认 DROP，网关指向小主机的设备流量会被丢掉（本机流量不受影响）。安装脚本检测到时给出提示和放行命令，不自动修改防火墙。
- **订阅 / 规则集的拉取也走规则**（mihomo v1.19.34 本地实测）：没设拉取分组时，内核拉取规则集的请求同样按当前规则分流；把规则集地址所在网段指向拒绝，会导致该规则集自己拉取失败（EOF）。需要直连的拉取地址不要被自己的规则拦截；需要代理时设置“经分组拉取”。
- **一次未复现的失联**：一次系统测试中开 TUN 后测试机约 2 分钟内拒绝新的 SSH 连接、之后自行恢复；随后在 TUN 下连续热加载时持续 ping 和新建 SSH 均零失败，未能复现。原因未明，保留开 TUN 前挂保险定时器的做法，小主机复验时留意。
- **运行时接口**（mihomo v1.19.34 darwin/arm64，2026-12-03，端到端环境实测）：`/proxies` 只有分组和内置项，订阅里的节点在 `/providers/proxies` 的各订阅下面（按 `/proxies/<节点名>` 单独查是 404）；单节点测速是 `GET /providers/proxies/<订阅>/<节点>/healthcheck?timeout=&url=`，`timeout` 和 `url` 缺一不可（地址为空时内核不会改用默认测速地址，直接失败）；`GET /group/<分组>/delay` 整组测速的同时会取消 url-test / fallback 分组的固定；测速记录按测速地址分开存在 `extra[地址].history`，`history` 是不区分地址的最近记录；`/rules` 的每条规则带 `extra.hitCount`、`extra.hitAt`（内核自己统计，热加载后重新计数，没命中过时 `hitAt` 是零时间）。`profile.store-selected` 下，同名分组在热加载后恢复上次的选择。
- **规则命中测试读到的东西**（mihomo v1.19.34 darwin/arm64，2026-12-03，集成测试实测）：内核先回 `200 Connection established` 再去连目标，所以被拒绝或拨号失败的连接客户端也先拿到 200，随后被关闭。连接表（`/connections`）只登记拨号成功的连接；出口是 REJECT 的连接也算拨号成功，会登记一条链路为 REJECT 的连接，一瞬后就没了。日志里每条 TCP 连接匹配后有一行：成功是 info `[TCP] <来源> --> <目标> match <类型>(<内容>) using <最外层分组>[<出口>]`，失败是 warning `[TCP] dial <出口> (match <类型>/<内容>) <来源> --> <目标> error: <原因>`；没有经过规则时只有 `using GLOBAL` 或 `using DIRECT`。出口名里可以有空格，来源后面在 Linux 上可能带进程信息，解析时要按来源地址的位置切分。
- **内核启动顺序**（mihomo v1.19.34 darwin/arm64，2026-12-03，循环实测）：API 服务先于配置应用完成就能应答；代理端口开始监听之后、转发通道打开之前，经代理端口的连接会被直接关闭（CONNECT 返回 200 后立刻 EOF，不进规则匹配，`/connections` 和日志里都没有）。所以内核就绪要以“经代理端口实际转发成功”为准：端到端环境一直这样判断，集成测试起初只等 API，偶发失败后改成同样判法。
- **systemd 控制**（测试机 Ubuntu 24.04，systemd 255）：D-Bus `ReloadUnit` 后 PID 不变、进程收到 HUP，`RestartUnit` 后换 PID；无 polkit 授权的用户读状态正常，重载 / 重启立即返回 `Interactive authentication required`，不会卡住。

**桌面版实测结论**（本机，macOS 26 arm64，mihomo v1.19.34，2026-12-09，用户在本机装 `.dmg` 逐项实测）

- **T9**：开 TUN 时管理服务绑定物理网卡（`IP_BOUND_IF`）的直连 TCP 和 DNS 都绕开了 TUN，预检、出口探测、规则集下载正常；TUN 开关、内核被杀后路由与 DNS 恢复正常；休眠唤醒、切换 Wi-Fi 后 TUN 与系统代理正常。
- **T10**：首次安装 helper 的管理员授权、App 升级后重新安装 helper、卸载后系统代理恢复、强制结束 App / 管理服务 / 内核后的表现均正常。

**`mihomo -t` 在只读目录下**（mihomo v1.19.34 darwin/arm64，2026-12-03 实测）：数据目录只读时校验能通过，前提是配置用到的 geo 数据库已经在目录里；缺库时它要联网下载，只读就报 `can't download MMDB: … permission denied`。所以更新服务对内核的数据子目录可写（内核平时也写这里），数据目录的其余位置（包括管理服务的数据库）只读。

提出但未决定的功能见 [暂缓与未决](../decisions/open.md)。
