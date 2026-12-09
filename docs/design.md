# Junction（枢纽）· 设计文档

- 版本：v1.0（2026-12-02，整理自需求讨论与评审）
- 相关文档：[开发文档](development.md) · [决策记录](decisions.md) · [开发进度](progress.md) · [开发规范](../AGENTS.md)

---

## 1. 概述

### 1.1 是什么

Junction 是一个自建的代理管理服务，跑在家里的一台 Linux 小主机上，作为**旁路由**为局域网里的指定设备提供透明代理，同时在网页上管理订阅、分组、规则，并能把同一套配置导出给出门在外的手机和电脑。

一句话：**不写代理内核，只写“管理层”**。代理由 mihomo（默认）或 sing-box 完成；Junction 负责保存配置、渲染成内核配置、校验、热加载、版本管理，外加一个网页。

### 1.2 目标

1. 节点（订阅）自动更新，不重启内核，DNS 和已有连接不中断。
2. 分流规则、分组、规则集在网页上编辑，草稿 → 应用 → 生效，可回滚。
3. 写错配置不会把服务搞挂。
4. 网页具备 zashboard 的全部运行时功能，最终不需要 zashboard。
5. 局域网指定设备不用装任何东西，把网关和 DNS 指向小主机即可走规则。
6. 出门在外的设备用和家里一样的配置。

### 1.3 不做

- 自研代理内核、多用户、订阅转换服务。
- 管理界面暴露公网（只有订阅链接可以选择经反向代理公开，见第 12 节）。
- 原版 Clash / ClashX（非 mihomo 内核）客户端的兼容。
- 可视化规则编辑器（规则和手动规则集保持“表单 + 逐行文本”）。

---

## 2. 需求

| # | 需求 | 验收标准 |
|---|---|---|
| R1 | 订阅自动更新且不重启内核 | mihomo：更新期间 DNS 和已有连接零中断；sing-box：节点有变化才重载，并安排在空闲时段 |
| R1b | 网页上增删改订阅（地址、名称、间隔） | 应用后立即有新节点可用，内核不重启；新地址预检失败时不允许保存 |
| R2 | 网页上增删改规则、分组、规则集 | 点“应用”后 2 秒内生效，内核不重启；开启“保存即应用”时保存即触发 |
| R3 | 配置写错不能把服务搞挂 | 校验失败拒绝应用，继续用旧配置；草稿保留并定位到出错条目 |
| R4 | 改坏了能回滚 | 保留全部历史版本，一键恢复 |
| R5 | 具备 zashboard 全部运行时功能 | 每项功能都能在自己的网页完成（见第 13 节） |
| R6 | 管理端只在局域网，有登录；订阅链接可经反向代理公开 | 管理端口带密码、不暴露公网；订阅使用独立端口，只提供 `/sub/:token` |
| R7 | 透明代理：Linux 小主机作旁路由 | 指定设备的 TCP / UDP / DNS 全部经过内核；未指定设备不受影响 |
| R8 | 兼容 mihomo 和 sing-box（官方版），网页上切换 | 同一份结构化配置可渲染给任一内核；不支持的功能置灰并说明原因 |
| R9 | 导出 Clash 配置，出门设备用同一套配置 | 可导入 mihomo 内核客户端；在家通过订阅链接同步，开启公网访问后在外也能同步 |
| R11 | 内核在线更新，版本不写死 | 网页上查看可用版本、更新到指定版本或最新稳定版、回滚到已安装的版本；更新前用新版本校验当前配置，失败自动回滚；可选自动更新 |
| R10 | 支持两种部署模式：docker（单容器）和 native（直接装在系统上，systemd 管理） | 除 TUN（透明代理）外两种模式功能一致（docker 不支持 TUN，决策 D43）；同一份数据目录可在两种模式间迁移；native 提供一键安装、升级、卸载脚本 |

---

## 3. 总体架构

```
浏览器 ──► 管理服务 manager（:8080，局域网）──内核适配器──► 当前内核：mihomo 或 sing-box
              │  ├ 配置编辑 API（订阅 / 分组 / 规则集 / 规则 / 设置）      （渲染 / 校验 / 应用 /
              │  ├ 渲染 + 校验 + 应用 + 版本                                 运行时接口 / 能力声明）
              │  ├ 反代 /kernel/* → 内核 Clash 兼容 API（白名单）
              │  └ 订阅端口（:8081，独立监听，只有 /sub/:token）◄── 用户的反向代理 ◄── 公网客户端
              └── SQLite（配置的唯一来源）

内核与管理服务始终是两个独立的被监管服务，监管者随部署模式不同：

  docker 模式（单容器）            native 模式（systemd）
  s6 ─┬─ init-config（oneshot）    junction-init.service   （oneshot）
      ├─ kernel   （root）         junction-kernel.service （root）
      └─ manager  （服务用户）     junction.service        （服务用户 junction）
  manager 用 s6-svc 控制 kernel    manager 经 polkit 授权，用 systemd D-Bus 控制 kernel
```

| 组件 | 职责 |
|---|---|
| 内核（mihomo / sing-box） | 代理、DNS、健康检查、测速、规则集拉取；mihomo 另外负责订阅拉取（provider） |
| 管理服务 | 存配置、经内核适配器渲染与校验、应用（mihomo 走 API 热加载，sing-box 走 SIGHUP 重载）、网页、导出；sing-box 下还负责定时拉订阅 |
| 监管者（s6 / systemd） | 分别监管内核和管理服务，任何一个崩溃只重启它自己；管理服务通过 `KernelController` 接口控制内核，不关心监管者是谁 |

**关键原则**

1. **管理服务挂了不影响代理**。内核由 s6（docker）或 systemd（native）直接监管，不是管理服务的子进程。
2. **配置文件只有管理服务一个写入者**。不允许任何脚本在启动时重新生成配置（ShellCrash 的教训）。
3. **结构化数据是唯一来源**，YAML / JSON 只是渲染产物。

---

## 4. 核心机制：为什么能“不重启”

| 场景 | mihomo 的做法 | 是否中断 |
|---|---|---|
| 节点更新 | 节点放在 `proxy-providers`，内核按 `interval` 自己拉取并原地替换；手动刷新 `PUT /providers/proxies/{name}` | 不中断 |
| 规则集更新 | 放在 `rule-providers`，同上 | 不中断 |
| 改规则 / 分组 / DNS | 渲染 → 校验 → `PUT /configs?force=true` 热加载 | 不重启进程 |
| 改订阅地址 | 先预检，再热加载（第 7.2 节） | 走该订阅的已有连接可能重连 |
| 改监听端口、TUN 开关 | 热加载，但会重新绑定 | 短暂闪断，页面提示 |
| 订阅拉取失败 / 内容坏 | 内核保留本地缓存的旧节点 | — |

**真正需要重启内核的情况**：在线更新 / 回滚内核版本（第 11.4 节）、改启动参数或运行环境、进程崩溃或卡死。少数字段（如 `geodata-mode`、`ebpf`、`iptables` 段）热加载是否生效需按固定版本实测，确认需要重启的字段记入清单，修改时提示“需重启后生效”。

**禁止事项（从 ShellCrash 学到的）**
- 不把节点直接写进 `proxies:`，必须用 `proxy-providers`。
- 不走“更新后重启”路径，只走热更新。
- 不让别的脚本重新拼配置。

> 已知风险：热加载时内核会短暂暂停并重建 provider，停顿时长未实测（见第 17 节）。双内核蓝绿切换方案已评估并暂缓（见决策记录 D2）。

---

## 5. 数据模型

### 5.1 两层数据

- **工作副本**：网页编辑的对象（草稿）。修改只写这里，不影响运行中的内核。
- **已应用版本（Revision）**：每次应用成功生成一条，保存当时工作副本的完整快照。内核运行的永远是某个 Revision 的渲染结果。

### 5.2 实体

```ts
// ---- 工作副本 ----
Subscription { id, name, url, interval, filter?, enabled,
               viaGroup?,                  // 经哪个分组拉取订阅 → provider 的 proxy 字段
               kind?: manual,              // 手动订阅（第 7.4 节）；不填为远程订阅
               content? }                  // 手动订阅的节点内容，等同账号凭据
Group        { id, name, type: select|url-test|fallback|load-balance,
               members: string[],          // 其他分组 ID / DIRECT / REJECT
               providers: string[],        // 订阅 ID
               filter?, excludeFilter?,    // 节点名正则
               testUrl?, testInterval?, tolerance?,
               order, auto?: region|fallback }   // 出口探测自动生成的分组
RuleSet      { id, name, behavior: domain|ipcidr|classical,
               kind: remote|inline,
               interval?, viaGroup?,                         // remote
               sources?: { mihomo?:  { url, format: mrs|yaml|text },
                           singbox?: { url, format: srs|json } },
               entries?: string[] }                          // inline，见 8.3
Rule         { id, order, type, value, target, noResolve, enabled, note }
               // type: DOMAIN / DOMAIN-SUFFIX / DOMAIN-KEYWORD / DOMAIN-REGEX / GEOSITE /
               //       IP-CIDR / IP-CIDR6 / GEOIP / SRC-IP-CIDR / DST-PORT / PROCESS-NAME /
               //       RULE-SET / MATCH
               // target: 分组 ID / DIRECT / REJECT
BaseSettings { mixedPort, allowLan, logLevel, ipv6, sniff,
               dns: 见第 9 节,
               tun: { enable, stack, autoRoute, autoRedirect, dnsHijack[],
                      excludeUid[] } }      // 额外排除的 uid；管理服务自身 uid 由渲染时自动加入，不在此处
RawOverrides { mihomo: string,             // YAML，深度合并到渲染结果
               singbox: string }           // JSON，同上
NodeRegion   { subscriptionId, nodeName, country, probedAt }

// ---- 版本与状态 ----
Revision     { id, createdAt, message, snapshotJson, snapshotHash, renderedConfig }
State        { appliedRevisionId, workingVersion, autoApply }

// ---- 不进 Revision 的运行数据 ----
KernelState  { active: mihomo|singbox }
ExportLink   { id, name, token, includeTun, allowPublic, viaInbound,
               rules[]: { type, value, target, noResolve, note },   // 额外规则（D59），target 可为 HOME
               matchTarget,                                         // 兜底目标，空表示沿用主规则
               withNodes,                                           // 经家里时同时带上订阅节点（D60）
               ownRules,                                            // 独立规则（D61），经家里时总是独立规则
               createdAt,
               lastFetchedAt, fetchCount, publicFetchCount, lastIp, lastSource }
PublicAccess { enabled, baseUrl, listen, trustedProxies[] }
```

### 5.3 规则

- **引用一律用 ID**：分组成员、分组引用的订阅、规则目标、`viaGroup` 都存 ID，渲染时换成名称。改名只改一处。规则集被规则按**名称**引用（`RULE-SET,<name>`），改名时同步更新规则和 DNS 设置里的引用。
- **是否有未应用修改**：工作副本规范化后的哈希 ≠ 已应用 Revision 的 `snapshotHash`。改回原样自动视为无修改。
- **编辑时只做结构检查**（引用存在、`MATCH` 在最后、`mrs` 只用于 domain / ipcidr、正则合法、原始覆盖不越界、DNS 设置合法），明显错误当场拒绝；完整内核校验放到应用时。只拒绝**本次修改新引入**的错误。
- **丢弃修改**：用已应用 Revision 的快照覆盖工作副本。
- **回滚**：把目标 Revision 的快照载入工作副本，再走一次应用，生成新 Revision（“回滚到 #n”）。历史保持线性。应用失败时工作副本恢复为回滚前的草稿；回滚后订阅地址与运行版本不同且没有暂存内容时，旧的订阅缓存先备份再删除，由内核按新地址重新拉取。
- **provider 缓存路径固定**：订阅 `./providers/proxy/<订阅ID>.yaml`，规则集 `./providers/rule/<规则集ID>.<ext>`，用户不可改。删除订阅 / 规则集时在应用成功后删除缓存文件。
- **存储**：SQLite 单文件，权限 600。

---

## 6. 配置生效流程

### 6.1 编辑（保存草稿）

```
保存一处修改（请求带 If-Match: workingVersion）
  → 版本不一致：409，前端提示刷新
  → 结构检查；失败 422，不写入
  → 写入工作副本，workingVersion + 1
  → 开启“保存即应用”：防抖 1 秒后触发应用
```

### 6.2 应用

```
点“应用”（或自动触发）
  0. 加锁；读事务内给工作副本拍快照（json + hash）；hash 未变 → 返回“无修改”
  1. 经当前内核适配器渲染完整配置，记录“行号 → 条目 ID”；有当前内核不支持的能力 → 列出并结束
  2. 写临时文件并用当前内核校验：
       mihomo   mihomo -t -d /data/mihomo -f /data/mihomo/tmp.yaml（-d 指向共享目录，共用 geo 数据库）
       sing-box sing-box check -c /data/singbox/tmp.json
     失败 → 用行号映射定位到条目，前端标红；geo 缺失翻译为“geo 数据库缺失，可配置 geox-url 镜像”
  3. 把本次涉及的订阅暂存内容写入 provider 缓存文件（7.2）；
     远程规则集没有缓存、或地址相对已应用版本变了 → 管理服务先下载写进缓存（直连经 DirectDialer，
     设置了“经分组拉取”时严格经该分组当前选中的节点，见 7.2），全部成功才写入；失败 → 定位到规则集并结束
  4. 原子替换正式配置文件（写 tmp 再 rename）
  5. 经适配器应用：
       mihomo   PUT $KERNEL_API/configs?force=true {"path": "<正式配置路径>"}
       sing-box s6-svc -h 发 SIGHUP，轮询 Clash API 确认恢复（会短暂断网）
     超时 → 同一份已校验配置重试一次（幂等）；明确失败或重试失败 → 恢复上一版文件再加载一次
     （内核按顺序处理加载请求，恢复时等待更久，等前一次超时的加载做完）
  6. 插入 Revision，State.appliedRevisionId 指向它
```

- 任何一步失败，工作副本不变，运行中的配置也不受影响。
- 同一时间只允许一个应用；应用期间进来的编辑照常写入，完成后仍显示“有未应用修改”。
- 热加载后分组选择由 `profile.store-selected`（sing-box：`cache_file.store_selected`）保留。
- 管理服务启动时比较磁盘上的配置与已应用 Revision 的渲染结果，不一致则告警，由用户选择导入还是覆盖。

---

## 7. 订阅

### 7.1 基本

- 订阅渲染为 `proxy-providers`，内核按 `interval` 自己拉取（sing-box 下由管理服务拉取，见第 11 节）。
- 地址在列表、日志、历史、预览中打码（只显示域名和最后 4 位）；编辑框点“显示”才回填完整地址。
- 被分组引用的订阅不允许删除。
- 也可以不填地址、直接粘贴节点（手动订阅，第 7.4 节）。

### 7.2 新增 / 修改地址（预检）

```
保存新地址时
  1. 管理服务请求新地址（超时 15 秒），请求方式与内核一致：
       User-Agent 与 mihomo 相同：clash.meta/<运行中内核的版本>（原始覆盖设置 global-ua 的情况在 M2-I4 处理）
       未设置 viaGroup：直连（经 DirectDialer，绕开 TUN）
       设置了 viaGroup：严格经该分组当前选中的节点（决策 D36）：
         分组已在内核里运行 → 按内核 /proxies 逐层找到实际节点（url-test / fallback 的当前选择）；
         还没生效（新建或改名后未应用）→ 按配置顺序选第一个可用出口（先成员、后订阅节点，跳过 REJECT）；
         节点配置从订阅缓存读出，由管理服务用 mihomo 的出站代码拨号；出口是 DIRECT 时直连，是 REJECT 时报错
  2. 用 mihomo 的解析代码检查（Clash YAML / base64 / 明文分享链接），应用 filter 后至少 1 个节点；
     失败返回原因（HTTP 状态码 / 内容是网页 / 0 个节点），不允许保存
  3. 内容暂存在管理服务目录（按订阅 ID）
应用时
  4. 暂存内容写入 provider 缓存文件 → 热加载后立即有节点
  5. PUT /providers/proxies/{name} 让内核自己再拉一次（拿到流量 / 到期信息，确认内核能拉通）
  6. 核对节点数
```

- 暂存内容只在应用时写入缓存；丢弃修改时删除暂存。预检通过的内容在管理服务里保留 30 分钟，期间保存无需再拉一次。
- 解析与内核一致：先按 Clash YAML，失败再按 base64 / 分享链接（mihomo `convert`）；filter 用反引号分隔多条、命中任一条保留；只解析 filter 命中的节点，任何一个无法解析（mihomo `adapter.ParseProxy`）就整份拒绝，因为内核也会拒绝。
- 应用失败时恢复订阅缓存的旧内容（旧配置的缓存路径相同）。
- 页面上的地址都是打码的；编辑时不改地址就原样提交打码值，服务端识别后保留原地址；“显示”经二次确认后单独取真实地址。
- **节点数核对**一律不自动回滚：不一致只提示“预检 N / 内核 M”；内核 0 个节点时红色告警并给出回滚按钮；内核拉取失败时提示“当前使用的是预检内容，请检查 viaGroup 或地址”。

### 7.3 出口地区探测与地区分组

- 节点名不带地区时（如 JMS 的 `c71s4`），管理服务提供“探测出口地区”：引入 mihomo 的 adapter 包，从 provider 缓存读节点，**自己拨号**请求 `https://ipinfo.io/json`，不经过内核。并发 5，超时 10 秒，失败记“未知”。
- 结果写入工作副本（`NodeRegion`），按国家生成 `订阅名-国家` 分组（filter 为节点名列表），另有 `订阅名-未分类` 兜底分组（`exclude-filter` 排除已探测节点），新节点和探测失败的节点自动落入兜底分组。
- 触发时机（决策 D41）：在「配置 › 分组」手动触发；另有两种自动触发，开关在「配置 › 高级」——“订阅地址变化后自动探测”（默认开，只对探测过的订阅，应用成功后在后台进行）和“每天自动探测”（默认关，时间可设，默认 04:00，对所有探测过的订阅）。结果写进工作副本：开着“保存即应用”时按正常流程应用，否则是一处“未应用修改”。自动探测期间配置被改了就放弃结果；触发原因和结果写进日志。
- 探测地址可用 `PROBE_URL` 配置（默认 `https://ipinfo.io/json`），应答里的 `country`（或 `country_code`）是两位国家代码。并发 5，每个节点 10 秒超时；一个节点都没探测到时不改动配置。
- 生成的分组带 `auto` 标记：地区分组是「订阅名-地区」（自动测速，filter 是这个地区的节点名列表），兜底分组是「订阅名-未分类」（手动选择，排除已归入地区分组的节点）。重新探测时按名称更新它们，所以自动生成的分组名称不能改；不再有节点的地区分组，没被引用就删掉；名字被别的分组占用时不动它并提示。
- 探测期间配置被别的页面改了（版本号不一致）时不写入，提示刷新后重新探测；同一个订阅同一时间只跑一个探测；页面断开就停止，不写入。

### 7.4 手动订阅（决策 D55）

没有订阅地址、只有几个自建节点或别人给的 socks5 / http 代理时，在订阅页选“手动填写”，直接粘贴节点：

- 内容格式与远程订阅一致，由 mihomo 的解析代码识别：一行一个分享链接（`ss://`、`vmess://`、`trojan://`、`vless://`、`hysteria2://`、`tuic://`、`socks5://`、`http://`、`https://` 等），或带 `proxies:` 的 Clash YAML；base64 编码的整份订阅也可以。
- 保存时就解析：解析失败、应用 filter 后 0 个节点都不允许保存，并说明原因；“测试”按钮只解析、不联网，列出节点和协议。
- 手动订阅没有地址、更新间隔和“经分组拉取”，也没有“立即更新”；filter、启用开关、被分组引用、出口地区探测与远程订阅相同。
- 渲染为 `type: file` 的 proxy-provider，路径仍是 `./providers/proxy/<订阅ID>.yaml`。应用时管理服务把内容写入这个缓存文件（与预检内容走同一步，失败时恢复旧文件），再热加载；所以导出、出口地区探测、经分组拉取读缓存的地方不用区分订阅来源。内容没有变化时不重写文件。
- 内容等同账号凭据：接口返回、历史、预览一律打码（`******`），差异只显示“内容已修改”；编辑时不改内容就原样提交打码值，服务端保留原内容；“显示”经二次确认后单独取原文。配置预览里只有缓存路径，没有节点。
- 远程订阅改为手动（或反过来）时按“来源变化”处理：旧缓存先备份，被新内容覆盖或删除，应用失败时恢复。

---

## 8. 分组、规则与规则集

### 8.1 分组

- 类型：手动选择 / 自动测速 / 故障转移 / 负载均衡（sing-box 只支持前两种）。
- 成员可以是其他分组、DIRECT、REJECT；也可从订阅按 filter / exclude-filter 取节点。
- 卡片可拖动排序；编辑时实时预览匹配到的节点；被引用的分组不能删除。

### 8.2 规则

- 从上到下匹配，命中即停，`MATCH` 必须最后。拖动排序，支持批量启用 / 停用 / 删除。
- 默认预置 `DST-PORT,853,REJECT`（阻止 DoT，配合 DNS 防泄漏）。
- **规则命中测试**：管理服务经内核代理端口对 `<域名>:<端口>` 发起 CONNECT，结果从两个地方读、谁先拿到用谁：连接表（用本地端口在 `/connections` 里找到这条连接，读 `rule` / `rulePayload` / `chains`）和内核日志（用来源地址认出这条连接的日志行）。连接建立后读连接表；被规则拒绝的连接在连接表里只停留一瞬，出口拨号失败的连接根本不登记，这两种主要靠日志。测完立即断开。结果有三种：连接成功、已拒绝（出口是 REJECT）、连接失败（带原因），并给出它对应已应用配置里的哪条规则（按内核的规则类型和内容，顺序找第一条）。测的是运行中的配置，不是草稿；按来源匹配的规则（SRC-IP-CIDR、PROCESS-NAME）测到的是管理服务自身；内核日志级别高于 info 时只能读到连接成功的结果（决策 D38）。
- 排序建议：自定义单条规则 → 具体服务 → 宽泛分类 → `geosite-cn` → `GEOIP,CN` → `MATCH`；前置的 IP 规则加 `no-resolve`。

### 8.3 规则集

| 来源 | 说明 |
|---|---|
| 远程 | 内核按间隔从 URL 拉取；首次（或换地址后）由管理服务在应用时预下载进缓存，内核热加载直接读缓存，不在热加载里联网（6.2 第 3 步）。每个规则集分别填 mihomo（mrs / yaml / text）和 sing-box（srs / json）地址；预置 MetaCubeX 常用规则集两种地址自动填好 |
| 手动（inline） | 网页上逐行编辑，内容随工作副本走草稿 / 应用 / 版本；渲染为两个内核的 inline 规则集；支持从文件导入；超过 5000 条提示改用远程。mihomo 遇到非法条目只记警告并跳过（`-t` 也能通过），所以保存时逐行检查，错误定位到行；已有错误条目在前面插入行不算新错误 |

手动规则集的写法（与内核无关，`#` 开头为注释）：

| behavior | 每行写法 | mihomo | sing-box |
|---|---|---|---|
| domain | `example.com`（精确）、`+.example.com`（自身及子域名） | 原样写入 `payload` | `domain` / `domain_suffix` |
| ipcidr | `10.0.0.0/8`、`2001:db8::/32`，单个 IP 自动补前缀 | 原样写入 | `ip_cidr` |
| classical | `DOMAIN-SUFFIX,x`、`IP-CIDR,x[,no-resolve]`、`DST-PORT,x`、`PROCESS-NAME,x` 等 | 原样写入 | 每行一条 headless rule |

---

## 9. DNS

### 9.1 设置项

| 设置 | 默认值 | 说明 |
|---|---|---|
| 监听 | `0.0.0.0:53` | 设备把 DNS 指向小主机 |
| 模式 | fake-ip | 可选 redir-host |
| 防 DNS 泄漏 | 开 | 非国内域名经代理查询默认 DNS（mihomo `respect-rules`） |
| 默认 DNS | Cloudflare / Google DoH | 国内域名以外的查询 |
| 国内域名判定 | `geosite-cn`、`private` | 引用域名类规则集（远程或手动均可） |
| 国内 DNS | 阿里 / 腾讯 DoH | 国内域名直连查询（`nameserver-policy`） |
| 国内返回真实 IP | 开（仅 fake-ip） | 国内域名加入 `fake-ip-filter` |
| 基础 DNS | `223.5.5.5`、`119.29.29.29` | 解析节点和 DoH 自身域名，必须是 IP，或 `system` 跟随系统 DNS（D56） |
| fake-ip 排除 | `+.lan`、`+.local` | 始终返回真实 IP |

### 9.2 防泄漏

- **内核自己泄漏**：为匹配 IP 规则解析境外域名时用了国内 DNS → 开启防泄漏后非国内域名经代理查境外 DoH。
- **设备绕过**：53 端口由 TUN `dns-hijack` 劫持；DoT（853）由预置规则拒绝；浏览器自带 DoH 会走代理但绕过 fake-ip，建议关闭；IPv6 DNS 见第 10.4 节。
- sing-box 对应：DNS 规则 `rule_set` 命中国内域名 → 国内服务器（开启真实 IP 时排在 fakeip 规则之前），`final` 为境外服务器并 `detour` 到代理分组。
- `system` 由内核读取系统当前的 DNS（桌面版在公司网络里就是公司 DNS），用于解析只有内网 DNS 认识的代理服务器域名；默认 DNS、国内 DNS 也可以填 `system`。
- 校验：默认 DNS、基础 DNS 不能为空；基础 DNS 必须是 IP 或 `system`；国内域名判定引用的规则集必须存在且不是 ipcidr 类；被引用的规则集不能删除。

---

## 10. 透明代理部署（旁路由）

### 10.1 形态

- 一台 Linux 小主机（x86 / NAS / 树莓派）作**旁路由**，主路由不动。
- 内核用 **TUN + auto-redirect** 接管经过这台机器的流量；只有**指定设备**把网关和 DNS 指向它。
- 代理端口 7890 保留，给不方便改网关的设备用。
- 先不代理 IPv6。

### 10.2 部署模式

| | docker 模式 | native 模式 |
|---|---|---|
| 适合 | 已经在用 docker 的 NAS / 小主机，只需要代理端口 | 需要透明代理（旁路由）；不想装 docker、资源紧张的设备（树莓派、ARM 盒子），或希望和系统更贴近 |
| 透明代理（TUN） | 不支持：设备手动设 HTTP / SOCKS 代理（决策 D43） | 支持 |
| 安装 | `docker compose up -d` | 一键安装脚本 `install.sh`（下载对应架构的发行包） |
| 监管 | 容器内 s6 | systemd |
| 程序位置 | 镜像内（内核在数据卷 `/data/kernels/`，可在线更新） | `/usr/local/bin/junction`；内核在 `/usr/local/lib/junction/kernels/<内核>/<版本>/`，`current` 链接指向当前版本 |
| 数据目录 | `./data` 挂载到 `/data` | `/var/lib/junction` |
| 配置（环境变量） | compose `environment` | `/etc/junction/junction.env` |
| 服务用户 | 固定 uid 10010 | 系统用户 `junction`（uid 由安装时分配） |
| 控制内核 | `s6-svc -h / -r` | systemd D-Bus（`ReloadUnit` / `RestartUnit`），polkit 只授权 `junction` 用户操作 `junction-kernel.service` |
| 升级 Junction 本身 | 改镜像版本重建容器 | 重新运行安装脚本（指定新版本），保留数据 |
| 升级内核 | 网页在线更新（第 11.4 节） | 网页在线更新（第 11.4 节） |
| 卸载 | 删除容器 | `uninstall.sh`：停服务、删除程序和 unit、恢复 sysctl / resolved 设置；数据目录默认保留 |

两种模式使用同一份数据目录结构（`manager/`、`mihomo/`、`singbox/`、`kernel.active`），数据目录可以直接拷贝迁移。

### 10.3 docker 模式

```yaml
services:
  junction:
    image: ghcr.io/jinglu99/junction:latest   # manager + 默认版本的 mihomo、sing-box + s6-overlay；测试版用 pre-release（D44）
    restart: unless-stopped
    network_mode: host                     # 不加 NET_ADMIN、不挂 /dev/net/tun：docker 模式不建 TUN（D43）
    volumes: ["./data:/data"]              # 与 native 的 /var/lib/junction 结构相同；内核版本放在 /data/kernels（root 所有）
    environment:
      LISTEN_ADDR: ${LAN_IP}:8080          # 管理端口，只绑局域网
      PUBLIC_LISTEN_ADDR: ""               # 订阅端口，只提供 /sub/:token；留空即不监听
      JUNCTION_ADMIN_PASSWORD: ...         # 设置时每次启动按它重设管理密码，设好后可删
      TZ: Asia/Shanghai                    # 自动更新的空闲时段按这个时区
```

完整示例见 `deploy/docker/docker-compose.yml`。镜像私有，拉取前先 `docker login ghcr.io`（D44）。

| s6 服务 | 类型 | 说明 |
|---|---|---|
| `init-config` | oneshot，root | 数据目录属主改为 10010（`/data/kernels` 除外，保持 root）；首次启动把镜像自带的内核放进 `/data/kernels`；用 `s6-svperms` 把 `kernel`、`kernel-update` 的控制权只开放给 10010 组；按 `JUNCTION_ADMIN_PASSWORD` 设密码；再以 10010 执行 `junction init`（库为空时生成 secret、默认设置 + `MATCH,DIRECT`，记为 Revision #1；配置文件丢失时按已应用版本重写；已应用版本开着 TUN 时报错，容器退出） |
| `kernel` | longrun，root | 读 `kernel.active`，exec 对应内核；finish 脚本记异常退出后被自动拉起的次数 |
| `manager` | longrun，uid 10010 | 网页与 API；`s6-svc -h` 重载、`s6-svc -r` 重启 / 切换 |
| `kernel-update` | longrun，root，平时不运行 | 内核更新服务：管理服务写好请求文件后 `s6-svc -o` 让它跑一次，执行 `junction kernel-update <实例>`（D48） |

内核服务的状态由 `s6-svstat` 对应到与 systemd 相同的说法（D48），看门狗和页面不区分部署方式。

### 10.4 native 模式

支持使用 systemd 的发行版（Debian 12+、Ubuntu 22.04+、Armbian 等），架构 amd64 / arm64 / armv7。OpenWrt（procd）不在范围内。

**systemd unit**

| unit | 类型 | 说明 |
|---|---|---|
| `junction-init.service` | oneshot，`RemainAfterExit=yes`，用户 junction | `junction init`，同 docker 的 `init-config` |
| `junction-kernel.service` | simple，root，`Requires=` / `After=junction-init.service`，`Restart=always` | `ExecStart=/usr/local/lib/junction/kernel-run`（读 `kernel.active` 后 exec 对应内核）；`ExecReload=/bin/kill -HUP $MAINPID` |
| `junction.service` | simple，用户 junction，`After=junction-init.service`，`Restart=always` | `junction serve`；`EnvironmentFile=/etc/junction/junction.env` |
| `junction-kernel-update@.service` | oneshot，root，模板 unit（实例参数为“内核-版本[-下载方式]”） | `junction kernel-update %i`：以 root 下载、校验、安装内核版本（第 11.4 节）；由管理服务按需启动。只能写内核目录、内核的数据子目录和报告目录，其余位置只读；结果写到 `/run/junction/update/<实例>.json` |

- 内核服务与管理服务互不依赖运行状态：`junction-kernel.service` 不 `Requires` 管理服务，管理服务崩溃或停止不影响内核。
- **polkit 规则**（`/etc/polkit-1/rules.d/50-junction.rules`）：只允许用户 `junction` 对 `junction-kernel.service` 执行 start / stop / restart / reload，以及启动 `junction-kernel-update@*.service`，不授予其他权限。
- 也可以不用 polkit，改为 sudoers 只放行 `systemctl reload|restart junction-kernel`；安装脚本默认用 polkit，没有 polkit 的系统退回 sudoers。

**安装脚本 `install.sh`**

1. 检查 systemd、架构、nftables、`/dev/net/tun`。
2. 下载发行包（含 `junction` 和默认版本的 mihomo、sing-box），校验 sha256 后安装到上述位置；之后的内核版本由网页在线更新。
3. 创建系统用户 `junction` 和数据目录（属主 junction，权限 700）。
4. 生成 `/etc/junction/junction.env`（交互填写或参数传入局域网地址）。
5. 宿主机准备：`ip_forward`、释放 53 端口（关闭 resolved stub）；修改前记录原值，供卸载时恢复。
6. 安装 unit 和 polkit 规则（没有 polkit 时安装 sudoers 规则，管理服务的 D-Bus 调用被拒时自动改用 `sudo -n systemctl`），`systemctl enable --now`。
7. 再次运行即为升级：只替换程序、重启管理服务，不重启内核。

**exclude-uid 的取值**：native 模式下服务用户的 uid 由系统分配，不能写死 10010。渲染配置时由管理服务把**自身运行的 uid** 自动加入 TUN 的 `exclude-uid`（docker 下同样如此，就是 10010），这一项不在页面上开放修改，避免误删导致预检和出口探测被二次代理。

### 10.5 宿主机准备（两种模式都需要）

- `net.ipv4.ip_forward=1`；
- 关闭 systemd-resolved 的 stub 监听（释放 53）；
- 数据目录属主为服务用户；
- 内核支持 nftables（auto-redirect 依赖）。

native 模式由 `install.sh` 完成。docker 模式不建 TUN、不做透明代理，以上几项都不需要（D43）；数据目录属主由容器的 `init-config` 处理，没有宿主机脚本（D48）。

### 10.6 要点

- **管理服务的流量必须绕开 TUN**：订阅直连预检、出口探测如果进了 TUN 会被分流或二次代理。manager 以独立的服务用户运行（docker 下 uid 10010，native 下为用户 junction），渲染时自动把自身 uid 加入 TUN 的 `exclude-uid`；需要走代理的请求显式发到 `127.0.0.1:7890`。
- **设备接入**：设备上手动填网关和 DNS 为小主机 IP，或主路由按设备下发 DHCP 选项。恢复：改回主路由。
- **IPv6**：内核不返回 AAAA；主路由开着 IPv6 时设备仍可能经主路由 IPv6 出去，建议在指定设备或主路由关闭 IPv6，页面提示。
- **热加载与 TUN**：`tun` 段不变时热加载不应重建网卡（待实测）；`tun` 段变化会短暂断网，页面提示。
- 开发调试可把 `tun.enable` 设为 false，退回代理端口模式。

---

## 11. 内核兼容（mihomo / sing-box）

### 11.1 内核适配器

数据模型和页面只面向适配器，每个内核一套实现：渲染、校验、应用、运行时白名单、节点格式转换、能力声明。能力声明驱动前端置灰。

| 能力 | mihomo | sing-box |
|---|---|---|
| 内核拉订阅（provider） | 有 | 无 → 管理服务按间隔拉取、转换为 outbounds，**节点有变化才重载**，默认推迟到空闲时段 |
| 热加载 | 有 | 无 → SIGHUP 重载，重建入站（含 TUN），短暂断网 |
| 分组类型 | 4 种 | select / url-test；其余置灰，校验时列出 |
| 分组 filter | 内核筛选 | 管理服务渲染时展开为节点列表 |
| 远程规则集格式 | mrs / yaml / text | srs / json（缺少地址时报不兼容） |
| GEOIP / GEOSITE 规则 | 原生 | 翻译为 `geoip-xx` / `geosite-xx` 规则集，缺少时报不兼容 |
| `no-resolve` | 原生 | 首个需要解析的 IP 规则前插入 `resolve` 动作 |
| 选择保持 | `profile.store-selected` | `cache_file.store_selected` |
| 运行时接口 | 完整 RESTful API | `clash_api` 子集；provider 详情、Geo 更新、DNS 查询等隐藏 |

### 11.2 通用设置 + 原始覆盖

- **通用设置**（BaseSettings）用表单编辑，按当前内核分别渲染。
- **原始覆盖**每个内核一份（mihomo YAML / sing-box JSON），深度合并到渲染结果上（对象递归合并、数组整体替换）。不允许写由管理服务生成的部分：mihomo 的 `proxies` / `proxy-groups` / `proxy-providers` / `rules` / `rule-providers`，sing-box 的 `outbounds` / `route.rules` / `route.rule_set` / `route.final`；保存时拒绝，渲染时也一律不合并这些键。
- 高级页的预览和检查由服务端按页面上未保存的草稿计算（`POST /api/preview`），与保存时的检查一致。
- 订阅预检的 UA：已应用的 mihomo 原始覆盖设置了 `global-ua` 时用它。

### 11.3 切换内核

- 在「设置」页切换。先用**当前已应用版本**为目标内核渲染并校验，有不兼容项则列出原因和“去修改”链接，不切换。
- 通过后：写 `kernel.active` → `s6-svc -r` → 确认新内核 API 恢复。断网几秒，二次确认。
- 切换内核不生成 Revision；版本历史与内核无关，回滚按当前内核渲染。

---

### 11.4 内核版本与在线更新

内核版本**不写死**：发行包只自带一个默认版本（`deploy/kernels.lock`），之后在网页上在线更新或回滚。

**版本来源**：只从官方 GitHub Releases 获取——mihomo 来自 `MetaCubeX/mihomo`，sing-box 来自 `SagerNet/sing-box`。版本列表、发布时间、更新说明和每个文件的 sha256（GitHub 提供的 digest）都从 GitHub API 读取；默认只显示稳定版，可选显示预发布版。

**不使用内核自带的 `/upgrade`**：它原地替换二进制，没有校验、不能回滚，也和“内核二进制只由 root 写入”的约束冲突，`/kernel/*` 反代继续拦截。

**更新流程**

```
用户选择“更新 mihomo 到 v1.19.35”（或自动更新触发）
  1. 管理服务启动 root 更新服务（native：junction-kernel-update@mihomo-v1.19.35-direct.service；docker：s6 的 kernel-update 服务，D48）
  2. 更新服务（root）：
     a. 从官方仓库下载对应架构的文件（直连，或经内核代理端口下载）
     b. 用 GitHub 提供的 sha256 校验，不一致即中止
     c. 解压到 kernels/<内核>/<版本>/（root 所有，管理服务只读）
     d. 用新版本校验当前已应用的配置（mihomo -t / sing-box check），不通过即中止，并把错误返回页面
  3. 切换 current 链接到新版本 → 重启内核（短暂断网）
  4. 健康检查：内核 API 可用、版本号正确、代理端口可用；30 秒内不通过 → 自动切回上一版本并重启
     （内核已经起来但报的版本不对时立即判定失败，不等满 30 秒）
  5. 记录到更新历史；保留最近 3 个已安装版本，更早的自动清理
```

- **回滚**：已安装的版本可一键切回（跳过下载，直接走第 2d 步之后的流程）。
- **版本列表**（`GET /api/kernel/versions`）：可用版本来自 GitHub，已安装版本扫描 `kernels/<内核>/` 下的版本目录，`current` 链接指向的记为当前。
  每个版本标出当前 / 已安装 / 更新 / 预发布；没有本平台文件的、GitHub 没有提供 sha256 的不能安装并说明原因。
  发布信息在管理服务的内存里缓存一小时（未登录的 GitHub 接口每个 IP 每小时只有 60 次；可以配置 `GITHUB_TOKEN` 提高额度和 `RELEASE_API_BASE` / `RELEASE_DOWNLOAD_BASE` 换成镜像）。
  取不到发布信息时已安装的部分照常显示，并说明原因；列表上能看到发布信息是什么时候取回来的。
- **只更新当前内核**：未在使用的内核（例如当前是 mihomo 时的 sing-box）也可以更新，只下载、校验、安装，不重启；切换内核时使用其已安装的版本。
- **自动更新**：“有新稳定版时提醒”默认开；“自动更新到最新稳定版”默认关。管理服务启动时和之后每天向官方检查一次当前内核的最新稳定版（能装到这台机器上的；检查失败一小时后重试），开了提醒时侧边菜单「设置」上标出。开了自动更新时，在**空闲时段**执行：服务器时间落在用户设置的时间窗口内（默认 03:00–06:00，结束早于开始表示跨午夜）**且**内核的活动连接数低于阈值（默认 20）；窗口过了还不空闲就等第二天。更新走与手动更新相同的编排（同一时间只跑一次），结果写入更新历史并标为“自动”；自动更新到某个版本没成功过（失败或被切回）就不再自动重试，提醒仍保留、可以手动更新。保存策略后立即按新策略检查一轮。策略存在 `settings` 表（`kernel_update_policy`）。
- **下载方式**：默认先直连，连不上（被挡、超时）自动改走内核的代理端口再试一次；GitHub 一旦有回应（哪怕是限流或 404）就不换路。更新策略里开了“只经代理下载”时，手动和自动更新都直接走代理端口。版本列表的接口请求同样先直连后代理。
- **安全**：管理服务不能写入内核二进制目录（内核以 root 运行，写入即提权）；下载和安装只由 root 更新服务完成，它只接受“内核名 + 版本 + 下载方式”三个参数，来源固定为上述官方仓库，必须通过 sha256 校验。
**更新服务的实现**

- 参数只有一个：`junction kernel-update <内核>-<版本>[-direct|proxy]`，不符合这一种形式直接拒绝；版本号只接受字母、数字、点、横线、下划线，版本目录必须是普通目录（不跟符号链接）。其余输入（内核目录、数据目录、GitHub 接口和下载前缀、token、代理地址、报告目录）都来自环境变量，不由管理服务逐次传入。
- 步骤：取发布信息（本平台文件的下载地址和 sha256）→ 下载并校验 sha256（下载和校验不一致都不留下任何东西）→ 解压到临时目录、改名成版本目录 → 用新版本校验当前已应用的配置（`mihomo -t` / `sing-box check`）→ 原子切换 `current` → 按版本保留最近 3 个（`current` 指向的一定保留）。**任何一步失败都不碰 `current`**；刚装上的版本校验不过时连版本目录一起删掉。
- 版本已经安装过时（回滚、重试）跳过下载，只校验和切换。
- 结果写进报告文件 `/run/junction/update/<实例>.json`（成功与否、出错的步骤、原因、切换后的版本、结束时间），管理服务读它；报告的结束时间早于这次发起时间的算上一次留下的旧报告。
- 经代理时用的代理地址是 `UPDATE_PROXY`（默认内核的代理端口 7890），管理服务和更新服务共用；管理服务连代理端口同样经 `DirectDialer`。
- **编排在管理服务里**（`kernelupdate.Updater`）：启动更新服务并读它的报告（更新服务失败退出时也以报告里的步骤和原因为准）→ 重启内核 → 健康检查 → 不正常时用更新服务切回原来的版本（已安装，不下载）、再重启和检查 → 记一条更新历史（`kernel_updates` 表：时间、内核、从哪个版本到哪个版本、结果 `updated` / `rolled_back` / `failed` / `installed`、说明、用时）。同一时间只跑一次更新；页面断开也会把这一次做完。
- **与管理服务内置解析代码的版本差异**：管理服务编译时引用的 mihomo 解析代码版本可能与运行中的内核版本不同，只用于预检和预览；最终以内核自身的校验结果为准。

## 12. Clash 配置导出与公网访问

### 12.1 导出内容

以**当前已应用版本**为准，始终按 mihomo 以“客户端模式”渲染（与旁路由当前内核无关）：

| 部分 | 处理 |
|---|---|
| 订阅 | 不导出订阅地址；以 `type: inline` provider 写入服务端已拉到的节点（订阅缓存），filter、健康检查照常；订阅还没拉到节点时不导出（D49） |
| 上网方式 | 每个链接可选“经家里的入站”（D58、D60、D61）：默认不带订阅节点，只写一个“家里（入站名）”节点，不导出分组，规则仍在客户端执行。可勾选“同时带上订阅节点”：订阅节点照常 inline，手动选择的分组“家里”排最前，自动类分组只放订阅节点。入站以已应用版本为准，不存在、已停用或没有对外地址时不导出 |
| 分组、规则、规则集 | 原样；手动规则集以 inline 写入 |
| 单独分流 | 上网方式为订阅节点时，可沿用主规则并加额外规则（排在主规则前面）、单独改兜底 `MATCH` 的目标（D59），也可以用独立规则；经家里时只能用独立规则（D61）：不带主规则，只有自己的规则和必填的兜底，可“从主规则复制”一次，不同步。目标随上网方式：订阅节点可选分组、直连、拒绝；只经家里可选家里、直连、拒绝；经家里 + 订阅节点四者都可选。存在导出链接上，保存后客户端下次更新订阅即生效，不影响内核；引用的分组或规则集被删除时不导出并提示第几条 |
| DNS | 保留防泄漏、国内 DNS、国内真实 IP；监听改为 `127.0.0.1:1053` |
| TUN | 默认不导出；链接选项开启时导出通用写法（无 `exclude-uid` / `auto-redirect`） |
| `external-controller` / `secret` / `bind-address` | 不导出；`allow-lan: false` |
| mihomo 原始覆盖 | 导出，去掉与上面冲突的键 |

目标客户端：Clash Verge Rev、Clash Meta for Android、FlClash、Clash Nyanpasu 等 mihomo 内核客户端。

### 12.2 获取方式

- **订阅链接**：局域网 `http://<小主机>:8080/sub/<token>`；开启公网后另有 `https://<公网地址>/sub/<token>`。响应头 `Content-Disposition: attachment; filename=Junction.yaml`、`profile-update-interval: 24`。
- **下载文件**、**二维码**。
- 未开启公网：客户端在家更新骨架和节点，出门用上次的版本，远程规则集照常从公网更新。开启公网：在外也能同步骨架和节点。
- 常带出门的设备建议在家也用客户端，不加入旁路由指定设备，避免两层代理。

### 12.3 公网访问

```
客户端 ──HTTPS──► 用户的反向代理（Caddy / nginx / Cloudflare Tunnel / frp）──► 127.0.0.1:8081（订阅端口）
```

- **独立端口**：订阅端口与管理端口完全分开，路由表里只有 `/sub/:token`，其他路径一律 404；反向代理配错也碰不到管理界面和 `/kernel/*`。监听地址在页面上设置（默认 `127.0.0.1:8081`；反向代理在本机用 127.0.0.1，在别处用局域网地址），开启公网访问并保存后当场启停，不能与管理端口、内核 API 端口相同；设了环境变量 `PUBLIC_LISTEN_ADDR` 时以它为准、页面只读（D45）。
- **默认关闭**：全局总开关 + 公网地址（必须 https）+ 每个链接单独“允许公网访问”。
- 页面根据地址和端口生成 Caddy / nginx / Cloudflare Tunnel 配置示例，并提供“检测公网可达”。
- **检测公网可达**：管理服务经 `DirectDialer` 访问 `<公网地址>/sub/<一次性探测 token>`（192 位随机，只在检测期间有效）。订阅端口对它照常回 404、不计入限流和错误，但会记下“到了”，由此区分“反向代理转到了订阅端口”和“反向代理自己回了 404”；再访问 `<公网地址>/`，返回 Junction 管理界面时判定为危险（反向代理指向了管理端口）。连不上时把 DNS、证书、连接被拒、超时（含 NAT 回环提示）翻译成处理办法。

### 12.4 安全

- token ≥ 128 位随机，可单独重置 / 删除，立即失效；常量时间比较；错误统一 404。
- 只信任“受信任的反向代理”（默认 `127.0.0.1`、`::1`）传来的 `X-Forwarded-For`。
- 每 IP 每分钟 10 次；10 分钟内 token 错误 5 次封禁 1 小时。
- 访问记录区分局域网 / 公网，记录来源 IP 和次数。
- 预览默认打码（节点只显示名称和类型），显示完整节点需二次确认；下载文件含完整节点，页面提示妥善保管。导出不带原始订阅地址。

---

### 12.5 入站：让外部设备连回家里（决策 D51）

- **做什么**：在小主机上开 Shadowsocks 2022 入站（VLESS Reality 在 M9-I3），出门在外的设备导入分享链接后经它上网。入站属于配置，和规则、分组一样走“编辑草稿 → 应用”，渲染为 mihomo 的 `listeners`，热加载生效、不重启内核；原始覆盖不能再写 `listeners`。
- **出口**：每个入站三选一——走主规则（不写 `proxy`，和家里设备一样分流）/ 全部直连（`proxy: DIRECT`）/ 固定走某个分组（`proxy: <分组名>`，按 ID 引用，被引用的分组不能删除）。不做每个入站一套独立规则。（mihomo v1.19.34 darwin/arm64，2026-12-05，集成测试与端到端测试实测三种出口。）
- **端口**：保存时检查不能与代理端口、DNS 监听端口、其他启用的入站相同；保存接口另外检查管理端口、内核 API 端口和开着的订阅端口；反过来订阅端口也不能用启用的入站端口。监听 `0.0.0.0`。外面要连得上，需要用户在路由器上做端口转发，页面上说明。
- **密钥**：新建时服务端按加密方式随机生成（16 或 32 字节，≥ 128 位），可“重置密钥”；换成长度不同的加密方式时自动重新生成。页面、历史、预览一律打码，差异只报告“修改了 密钥”；分享链接和二维码含完整密钥，二次确认后才显示。
- **分享**：整页一个“对外地址”（公网 IP 或 DDNS 域名，不带协议和端口），按 SIP002 生成 `ss://` 链接和二维码；链接格式用 mihomo 自己的分享链接解析代码验证。当前设置还没应用时提示“应用后才能连上”。
- **范围**：只在旁路由上开，导出给客户端的配置里不带入站；导出链接可以选经某个入站连回家里（12.1，D58），这个入站被导出链接使用时不能删除。sing-box 暂不支持（M6），页面置灰并说明原因。

## 13. 运行时功能与内核接口反代

### 13.1 功能（对齐 zashboard）

| 页面 | 功能 | 接口 |
|---|---|---|
| 概览 | 速率曲线、累计流量、内存、连接数、内核版本、各设备流量、分组当前选择、分组流量（13.5）；快捷开关（D57）：运行模式（临时）、TUN（只改 TUN 并立即应用，有草稿或 docker 部署时置灰）、桌面版系统代理 | WS `/traffic` `/memory` `/connections`、GET `/version`、`PATCH /configs`、`PUT /api/tun`、`/api/desktop/system-proxy`、`/api/traffic/groups` |
| 代理 | 分组与节点、切换、单节点 / 整组测速、固定 / 取消固定、订阅流量与到期、立即更新、健康检查 | `/proxies`、`/group/{name}/delay`、`/providers/proxies` |
| 连接 | 活动 / 已关闭连接、搜索、按设备 / 链路筛选、排序、暂停、断开单条 / 全部、详情 | WS `/connections`、DELETE `/connections` |
| 运行规则 | 生效规则与命中次数、规则集条目与更新 | `/rules`、`/providers/rules` |
| 日志 | 实时日志、级别过滤、搜索、暂停、清空 | WS `/logs` |
| 设置 | 内核切换、模式、日志级别（临时）、更新 Geo、清 fake-ip / DNS 缓存、DNS 查询、主题、重启内核（二级菜单 + 二次确认）、备份导出 / 导入（M4-I2） | `PATCH /configs`、`/configs/geo`、`/cache/*/flush`、`/dns/query`、`/restart` |

- 通过 `PATCH /configs` 改的参数是临时的，重启后恢复；需要长期保留的参数放进通用设置。
- 升级内核在「设置 › 内核」中在线完成（第 11.4 节）：查看可用版本与更新说明、更新、回滚、自动更新设置、更新历史。

### 13.2 `/kernel/*` 反代白名单

浏览器只和管理服务通信（同源，无 CORS，不接触 secret）。反代按白名单放行，其余 403：

| 放行 | 说明 |
|---|---|
| GET `/version` `/configs` `/proxies[/...]` `/group/{name}/delay` `/providers/...` `/rules` `/connections` `/dns/query` | 查询、测速、健康检查 |
| WS `/traffic` `/memory` `/connections` `/logs` | 实时数据 |
| PUT / DELETE `/proxies/{group}` | 切换、固定 |
| PUT `/providers/proxies/{name}` `/providers/rules/{name}` | 立即更新 |
| DELETE `/connections[/{id}]` | 断开 |
| PATCH `/configs` | 只允许 `mode`、`log-level` |
| POST `/configs/geo` `/cache/fakeip/flush` `/cache/dns/flush` `/restart` | 维护 |

明确拦截 `PUT /configs`（重载只能走 `/api/apply`）和 `/upgrade`、`/upgrade/ui`（内核升级只走第 11.4 节的更新流程）。

- `/kernel/*` 需要登录；反代注入 secret，不把浏览器的 Cookie 转发给内核；路径按转义后的形式匹配（分组名里的 `/` 不会越级）。
- 设置页的“重启内核”经 `POST /restart`：内核自己重新执行一次（进程号不变，仍由原来的监管者监管），几秒后恢复；分组选择保留，临时的运行参数恢复为配置里的值。页面上的重启要过两道确认（确认影响，再输入“重启”）。内核已经不响应时（第 13.3 节的告警）和内核在线更新时（第 11.4 节），重启由管理服务经 `KernelController` 交给监管者执行。
- M1–M2 托管的 zashboard 已在 M3 撤掉：运行时页面全部自研，`/ui/` 不再存在。

### 13.3 内核无响应检测（看门狗）

- 管理服务每 5 秒探测一次内核 API（`GET /version`，单次 3 秒超时）；**连续 2 次失败**才判定为“没有响应”，偶尔失败一次、启动时的第一次探测都不算。恢复以一次成功为准。
- 判定为没有响应时读内核服务的状态（systemd，M8 起还有 s6），用来分清三种情况：进程在运行但不响应、服务正在启动（被自动拉起）、服务已经失败（带上被拉起的次数）。读不到（没有监管者）时只说“连不上内核”。
- **所有页面顶部**显示告警：原因、已持续的时长、探测到的原始错误，以及“重试”（立刻探测一次）和“重启内核”。页面每 5 秒读一次状态，不用刷新。顶栏的状态点同步变色。
- **内核不响应时的“重启内核”经监管者执行**（`POST /api/kernel/restart` → `KernelController.Restart`）：内核自带的 `/restart` 要靠它的 API，那时调不通。重启后最多等 30 秒，期间每秒确认一次内核是否恢复。没有监管者的环境不提供这个按钮，提示在服务器上重启。
- 状态变化写进管理服务的日志（“内核没有响应”“内核已恢复响应”，带上时长和原因），事后可以在 journal 里查到。
- **可选自动重启**（决策 D42，默认关）：开关和策略在设置页「内核」卡片——无响应多久后重启（默认 60 秒，15 秒～30 分钟）、两次自动重启的最短间隔（默认 10 分钟，1 分钟～24 小时，间隔内只告警）。只在“进程在运行但不响应”时重启；“正在启动”“已经失败”交给监管者，没有监管者时不重启。经 `KernelController.Restart` 执行，写日志；`GET /api/kernel` 带上最近一次自动重启的时间和结果。

### 13.4 备份与恢复

- **备份**是数据库此刻的一致快照（`GET /api/backup`，下载 `.db` 文件）：工作副本（含未应用的修改）、全部历史版本、订阅预检的暂存内容和其他设置。**不含登录密码和内核 secret**（这两项属于本机），文件里也不留痕迹。
- **导入**（「设置 › 备份与恢复」，`POST /api/backup/restore`）在替换任何东西之前先做完全部检查，任何一项不过都直接拒绝、什么都不改：
  1. 是 Junction 的备份（旧版本的自动迁移到当前版本；来自更新版本的拒绝）；
  2. 备份里已应用的配置在当前内核上能通过校验；
  3. 内核缓存里没有的订阅都拉得到（与预检相同的方式；先拉直连的，再拉经分组的）。
- 通过后：替换数据库（保留本机的登录密码和内核 secret；工作副本的版本号往前走，让其他页面里的旧版本号失效）→ 让内核切到**备份里已应用的版本**，不新增历史版本；工作副本里没应用的修改原样保留。替换之后加载失败时，数据库、配置文件和订阅缓存全部恢复原样。
- 备份里有订阅地址，等同于账号凭据：页面提示妥善保管。

---

### 13.5 分组流量统计（决策 D50）

- **采集**：管理服务每 2 秒读一次内核的连接列表（可选能力 `kernel.TrafficSource`；mihomo 为 `GET /connections`，直接调内核 API，不经 `/kernel/*`），按连接 ID 算出与上次读数之差。启动时的第一次读数只记起点，避免重启管理服务后同一段流量记两次；读数变小（不应出现）按 0 记。
- **归属**：连接的链路是“出口, 内层分组, …, 最外层分组”（mihomo v1.19.34 darwin/arm64，2026-12-05，集成测试实测）；除出口外的每一层分组各记一份，同一分组只记一次。链路里只有出口（规则直接指向 DIRECT / REJECT）的记为“未经分组”。另记“合计”，每条连接只算一次，所以各分组相加会超过合计。分组按已应用配置换成 ID 记；GLOBAL 等内核自带、配置里没有的分组按名称记。
- **存储**：表 `group_traffic` 按天（服务器时区）和分组累计上传 / 下载，内存里先攒着，每分钟和退出时写入；写入失败时留到下次。保留 90 天。不随备份导入恢复（备份恢复只替换配置相关的表）。
- **展示**：概览页「分组流量」卡片，今天 / 近 7 天 / 近 30 天，按流量从多到少；改过名的分组显示现在的名称，已删除的分组标“已删除”；“未经分组”排在最后。卡片注明“各分组相加会超过合计；不到 2 秒就结束的连接可能统计不到”。内核不支持时卡片置灰并说明原因。

## 14. 网页

- 技术：Vite + Vue 3 + Element Plus，打包后由 Go `embed` 进二进制。
- 品牌：名称 Junction（枢纽）；Logo 为“节点网络”图形（中心节点连三个外围节点）；主色信号橙 `#ea580c`，Logo 渐变 `#fb923c → #c2410c`。
- 布局：左侧菜单分“运行”（概览 / 代理 / 连接 / 运行规则 / 日志 / 设置）和“配置”（规则 / 分组 / 订阅 / 规则集 / 导出 / 历史 / 高级）；顶栏显示内核与版本、模式、实时速率、主题切换。
- **配置页状态栏**：显示“N 处修改未应用 / 配置与内核一致 / 上次应用失败”，提供查看差异、丢弃、应用，以及“保存即应用”开关。页面每 5 秒读一次状态，后台的变化（自动探测写了草稿、自动应用、其他页面的修改）不用刷新页面就能看到；草稿版本号变了时整份重新读草稿。
- **应用弹窗**：按步骤显示进度（渲染 → 校验 → 写缓存 → 替换文件 → 热加载 / 重载 → 记录版本）；失败时列出错误并“去修改”定位到条目；订阅相关的核对结果以提示呈现。
- 页面：规则、分组、订阅、规则集、导出、历史（条目差异 / YAML 差异 / 完整配置 / 回滚）、高级（通用设置表单 + 两个原始覆盖编辑器 + 双内核完整配置预览与不兼容提示），以及第 13 节的运行时页面。
- 支持浅色 / 深色主题、手机布局（规则表改为卡片列表）；界面目前只有中文。

---

## 15. 安全汇总

- 管理密码 bcrypt 存储；内核 secret 随机生成，只有管理服务知道；两者属于本机，不进备份，导入备份时保留。
- 内核的版本目录名只接受字母、数字、点、横线、下划线，且必须是真正的目录（不接受符号链接）；发布信息只从内核的官方 GitHub 仓库取，`GITHUB_TOKEN` 只留在管理服务，不下发给浏览器。
- 订阅链接等同凭据：数据库权限 600；日志、API 返回、历史、差异、预览均打码。
- 端口：9090 只绑 127.0.0.1；8080 只绑局域网；8081 订阅端口独立、只有 `/sub/:token`。
- 入站（12.5，D51）是用户主动开启的对外代理入口：默认没有；每个入站独立随机密钥（≥ 128 位），页面和历史打码、显示需二次确认、日志不记密钥；端口不能与管理端口、订阅端口、内核 API 端口重复；只接受带正确密钥的代理连接，不暴露任何管理功能；需要用户自己在路由器上做端口转发。
- 管理服务以非 root 的服务用户运行；native 模式下 polkit / sudoers 只授权它操作 `junction-kernel.service`，不授予其他系统权限。
- `/kernel/*` 白名单；配置文件唯一写入者；原始覆盖不能越界。
- 不做 CSRF 防护（局域网管理端，已评估接受，见决策记录 D6）。

---

## 16. macOS 桌面客户端（M5）

完整设计见 [`superpowers/specs/2026-12-08-desktop-design.md`](superpowers/specs/2026-12-08-desktop-design.md)，决策 D17、D53。

- 目标：Mac 本机运行内核，接管本机全部流量（含终端、命令行工具），出门可用。只做 macOS，只给用户本人用；配置与旁路由**各自独立**（可用备份导入复制一份作起点）；不做按网络环境自动启停。
- 架构：Tauri 壳（托盘、开机自启、新版本提示）+ WebView（同一套前端，接口地址与 token 由壳注入）+ 管理服务（壳的子进程，用户身份，127.0.0.1 随机端口）。内核由 root 的 launchd 守护进程 helper 托管，管理服务经 `KernelController` 的 helper 实现控制它；管理服务挂了不影响代理。
- helper：首次需要时经管理员密码安装；只接受白名单操作，校验对端 uid；内核与 helper 复制到 root 所有目录并校验 sha256，内核随 App 升级。
- TUN 在配置里，托盘或概览页切换生成只改 TUN 的版本并立即应用（有未应用草稿时禁用）；概览页也有系统代理开关（D57）；系统代理是本机运行时状态，开启前记录原设置、关闭和异常时恢复。
- 不签名公证；旁路由专属功能（公网访问、导出、内核在线更新、密码登录）在桌面端隐藏或置灰并说明原因。
- 管理服务绕开 TUN：macOS 没有 `exclude-uid`，直连改为绑定物理网卡（`IP_BOUND_IF`，DNS 同样走绑定网卡的拨号器）；是否真正绕开待本机实测（M5-I1，见第 17 节 T9）。
- 登录：壳每次启动生成随机 token，窗口用它换会话（`/api/desktop/session`），托盘用 `Authorization: Bearer`；没有密码登录，会话失效时登录页提示从菜单栏重新打开。
- 托盘：状态、TUN（有未应用草稿时禁用）、系统代理、打开窗口、登录时自动启动（自启时不弹窗口）、检查新版本（只提示并打开发布页）、卸载系统组件、退出。退出 = 关系统代理、停内核；“开着系统代理”的意愿保留，下次启动在内核就绪后恢复；`mixed-port` 改了系统代理跟着改。
- 进程关系：壳崩溃时管理服务自行退出，内核与系统代理保持原状（不会断网，但不会指向已停的端口）；管理服务反复崩溃时壳放弃重拉，直接让 helper 关系统代理、停内核后退出。

---

## 17. 待实测与未决事项

**需在本地、固定内核版本上实测**（Linux 专属行为用本地 Linux 虚拟机或容器；随对应迭代进行，见开发文档第 10 节；决策 D31）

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

**`mihomo -t` 在只读目录下**（mihomo v1.19.34 darwin/arm64，2026-12-03 实测）：数据目录只读时校验能通过，前提是配置用到的 geo 数据库已经在目录里；缺库时它要联网下载，只读就报 `can't download MMDB: … permission denied`。所以更新服务对内核的数据子目录可写（内核平时也写这里），数据目录的其余位置（包括管理服务的数据库）只读。

**提出但未决定的功能**

- 导入现有配置（如 ShellCrash 生成的完整配置）解析为结构化数据。
- 逻辑规则 `AND / OR / NOT`。
- 界面英文。

---

## 18. 里程碑

| 里程碑 | 内容 | 预计 |
|---|---|---|
| M0 | 界面 demo（已完成） | 已完成 |
| M1 | 数据模型、渲染、校验、应用 / 丢弃 / 差异、热加载、规则页、反代 zashboard；**native（systemd）部署**；内核适配器接口、`KernelController` 接口（先实现 systemd）、通用设置 + 原始覆盖、规则集多内核地址（只实现 mihomo） | 2～3 周 |
| M2 | 分组、订阅（预检）、规则集（远程 + 手动）、DNS 设置、历史与回滚 | 1～2 周 |
| M3 | 自研运行时页面替换 zashboard；出口地区探测；规则命中测试；高级页 | 1～2 周 |
| M4 | 看门狗（内核无响应检测与告警）、备份导出 / 导入、内核在线更新与回滚 | 1～2 周 |
| M5 | macOS 桌面客户端 | 4～6 周 |
| M6 | sing-box 适配器与内核切换 | 2～3 周 |
| M7 | Clash 配置导出与公网访问 | 3～5 天 |
| M8 | docker 部署（不支持 TUN，D43）：单容器 + s6、`KernelController` 的 s6 实现、镜像与 compose、docker ↔ native 数据迁移验证 | 3～5 天 |
| M10 | 旁路由能力补齐与体验增强（规划，来自与 OpenClash 的对比）：设备识别与按设备分流、大陆 IP 绕过 TUN、IPv6 透明代理；规则模板、导入现有配置、逻辑规则；解锁检测、通知、设备流量与节点延迟历史、草稿命中测试、多套方案、界面英文。每项开始前先确认方案，涉及第 17 节未决事项的先做决策 | 按迭代逐项评估 |

> 开发顺序：先只做 native 部署，docker 放到最后（M8）。在此之前代码仍按 `KernelController` 接口和可配置路径编写，不写死 systemd，保证 M8 只需新增实现而不改业务代码。

---

## 19. 测试清单（验收）

| 项目 | 方法 | 通过标准 |
|---|---|---|
| 更新不中断 | 每秒代理请求 + DNS 查询，同时连续 20 次订阅刷新 | 零失败 |
| 改规则不中断 | 播放视频时应用 20 次规则修改 | 不卡顿，连接数不清零 |
| 坏配置 | 提交非法规则并应用 | 定位到该条规则，服务照常，草稿保留 |
| 原始覆盖越界 | mihomo 覆盖写 `rules:` / sing-box 覆盖写 `outbounds` | 保存被拒绝 |
| 草稿不生效 | 修改但不应用 | 内核不变；丢弃后恢复 |
| 并发编辑 | 两个标签页基于同一版本先后保存 | 后者 409 |
| 坏订阅 / 改地址 | 返回 HTML、404 的地址；正常新地址 | 前两者拒绝且旧节点不变；后者立即生效 |
| 预检与内核一致 | 按 UA 返回不同内容的订阅 | 节点数一致，流量 / 到期立即显示 |
| 经分组拉取 | 直连不通的订阅设置 viaGroup | 预检和内核拉取都成功 |
| 改地址未应用 | 保存新地址不应用，重启内核 | 仍是旧节点 |
| 手动规则集 | 写入错误行；改正后应用 | 拒绝并标出行；生效后命中测试能命中 |
| 回滚 | 恢复上一版本 | 规则与工作副本回到旧值，生成新版本 |
| 反代白名单 | 经 `/kernel` 调 `PUT /configs`、`/upgrade`、带 `allow-lan` 的 PATCH | 403 |
| 管理服务宕机 | 停 manager / s6 下 kill manager | 代理照常，manager 被拉起 |
| 内核无响应 | 结束内核进程（或停掉内核服务），页面开着不刷新；再在告警里点“重启内核” | 约 15 秒内出现告警并说明原因；重启后告警消失，流量恢复；日志里有记录 |
| 入站 | 开 Shadowsocks 入站，分别设三种出口；手机经分享链接连回来访问被主规则拒绝的网站 | 走主规则时被拒绝、全部直连时能访问、固定分组时经该分组；页面和历史里看不到密钥 |
| 分组流量 | 兜底规则走两层嵌套分组，经它下载一段文件；另有一条直连的连接；重启管理服务后再看 | 外层、内层分组都计入这段流量，直连列为“未经分组”；重启后之前的统计还在且没有重复计入 |
| 内核版本列表 | 设置页查看可用版本和已安装版本；勾选含预发布版；接口取不到发布信息 | 当前 / 已安装 / 更新 / 预发布的标记正确；不能安装的版本说明原因；取不到时已安装的照常显示并说明原因 |
| 备份与恢复 | 下载备份 → 改配置并应用 → 导入备份；再导入一个不是备份的文件、来自更新版本的备份 | 配置和历史回到备份时的样子并已在内核生效，登录密码不变，订阅重新拉取；后两种被拒绝并说明原因，什么都不变；备份文件里搜不到内核 secret |
| 透明代理 | 指定设备访问被墙网站、QUIC、游戏 | 走规则；未指定设备不受影响 |
| DNS 劫持 / 泄漏 / DoT | 设备设 8.8.8.8；泄漏检测网站；开启 Private DNS | 被劫持；只见境外 DoH；DoT 被拒并退回 |
| 国内真实 IP | `nslookup baidu.com` / `google.com` | 前者真实 IP，后者 198.18.x.x |
| IPv6 | test-ipv6 类网站 | 不返回 AAAA，出口为节点 IPv4 |
| 绕开 TUN | 预检直连、出口探测 | 确实直连，探测不被二次代理 |
| 热加载不重建 TUN | 只改规则并应用，持续 ping / 下载 | 不断网 |
| 首次启动 / 配置丢失 | 清空数据目录后启动；删除配置文件后重启（两种模式各一次） | 生成 Revision #1；按已应用版本重写 |
| native 安装 / 卸载 | 在 Debian 12、Ubuntu 24.04、Armbian（arm64）上运行安装脚本，再卸载 | 服务正常运行、透明代理可用；卸载后 sysctl、resolved 恢复原值，数据目录保留 |
| native 权限边界 | 以 junction 用户尝试操作其他 systemd 服务 | 被拒绝；只能控制 junction-kernel.service |
| 模式迁移（M8） | docker 的 `./data` 拷贝到 native 的 `/var/lib/junction` 后启动；native 数据（TUN 开 / 关各一次）拷贝到 docker 后启动 | 配置、版本、导出链接完整保留；TUN 开着的 native 数据在 docker 下拒绝启动并说明处理办法 |
| docker 不支持 TUN | docker 模式下查看设置页 TUN 开关；经接口开启 TUN | 开关置灰并说明原因；接口拒绝 |
| 双内核 | 同一 Revision 分别渲染校验；fallback 分组时切换；mihomo ↔ sing-box | 都通过；切换被拒并列出；切换后功能正常 |
| sing-box 订阅 | 内容不变 / 变化 | 不变不重载；变化在空闲时段重载 |
| 内核在线更新 | 更新到新版本；sha256 被篡改的文件；新版本校验当前配置失败；新版本启动后健康检查失败 | 正常更新成功；后三种均中止或自动回滚，内核保持可用 |
| 内核回滚 | 切回已安装的上一版本 | 切换成功，配置不变 |
| 更新权限边界 | 以 junction 用户尝试直接写内核目录、改 current、写报告目录；给更新服务传不合法的实例名 | 均被拒绝，内核和 current 不变；更新服务只能写内核目录、内核数据子目录和报告目录 |
| 导出 | 订阅链接 / 二维码导入客户端；检查内容 | 导入成功、一致；无 secret / exclude-uid / auto-redirect |
| 公网访问 | 移动网络更新；访问 `/`、`/api/*`、`/kernel/*`、未开启公网的链接；伪造 XFF；错误 token 爆破 | 能同步；其余全 404；按真实 IP 限流；第 5 次后封禁 |

---

## 附录 A：管理服务 API

全部 JSON，前缀 `/api`，需要登录。修改工作副本的接口必须带 `If-Match: <workingVersion>`。

| 方法 | 路径 | 说明 |
|---|---|---|
| GET/POST/PUT/DELETE | `/api/subscriptions[/:id]` | 订阅 |
| POST | `/api/subscriptions/test` | 预检地址，不保存 |
| POST | `/api/subscriptions/:id/refresh` | 立即更新（转内核） |
| GET/POST/PUT/DELETE | `/api/groups[/:id]` | 分组 |
| PUT | `/api/groups/order` | 分组排序 |
| GET/POST/PUT/DELETE | `/api/rulesets[/:id]` | 规则集（远程 / 手动） |
| PUT | `/api/rules` | 规则列表（整体提交，含顺序；读取经 `/api/working`） |
| POST | `/api/rules/test` | 规则命中测试（body：`host`、`port`，端口不填按 443）；返回状态（连接成功 / 已拒绝 / 连接失败）、内核匹配的规则和内容、出口链路、失败原因，以及对应已应用配置里的哪条规则（`matched`，对不上或没有经过规则时为空） |
| PUT | `/api/base-settings` | 通用设置（读取经 `/api/working`；M1-I14 先提供接口，页面在 M2） |
| GET / PUT | `/api/raw-overrides/:kernel` | 原始覆盖 |
| GET / PUT | `/api/probe-policy` | 出口地区自动探测：地址变化后自动探测、每天自动探测及时间 |
| POST | `/api/probe-regions` | 出口地区探测（body：`subscriptionId`，带 If-Match）。以事件流推送：`start`（节点总数）、每个节点一条 `node`、最后一条 `result`（是否写入、新的版本号、生成或更新的分组、没探测到的节点、需要处理的问题） |
| GET | `/api/state` | 版本号、已应用版本、未应用修改、保存即应用 |
| GET | `/api/working` | 工作副本（含版本号，订阅地址打码） |
| GET | `/api/applied` | 已应用版本的快照（打码） |
| PUT | `/api/state/auto-apply` | 保存即应用开关 |
| GET | `/api/diff` | 工作副本 vs 已应用（按条目，打码） |
| POST | `/api/discard` | 丢弃修改 |
| POST | `/api/validate` | 只校验 |
| POST | `/api/apply` | 应用（返回步骤进度、错误、提示） |
| GET | `/api/revisions` | 历史版本列表（最近 200 个） |
| GET | `/api/revisions/:id` | 版本详情：条目数 + 按当前内核重新渲染的完整配置（打码） |
| GET | `/api/revisions/:id/diff?base=` | 从 base 版本到该版本的条目差异；不传 base 时与空配置比较 |
| POST | `/api/revisions/:id/restore` | 回滚（带 If-Match，返回与应用相同的步骤进度）；失败时恢复原草稿 |
| GET | `/api/preview` | 当前工作副本的完整配置预览（打码） |
| POST | `/api/preview` | 用未保存的通用设置 / 原始覆盖草稿渲染预览（打码），并返回这两部分的检查结果 |
| GET | `/api/kernel` | 当前内核与运行状态：是否响应（`running`）、从何时开始（`since`）、连续失败次数、最近一次错误、内核服务的状态（`service`，没有响应时才有）、能不能从网页重启（`controlled`） |
| POST | `/api/kernel/check` | 立刻探测一次内核，返回同上（页面上的“重试”） |
| POST | `/api/kernel/restart` | 经监管内核的服务重启内核（内核不响应时用）；没有监管者时返回 422 |
| GET / PUT | `/api/kernel/watchdog-policy` | 看门狗自动重启：开关、无响应多久后重启、两次自动重启的最短间隔 |
| PUT | `/api/kernel` | 切换内核（M6） |
| GET | `/api/kernel/versions?kernel=&prerelease=1&refresh=1` | 一个内核的可用版本（GitHub；每个带是否已安装、是否比运行中的新、能不能装及原因）、已安装版本、正在运行和 current 指向的版本；`refresh=1` 不用缓存重新取。取不到发布信息时仍是 200，带 `error` |
| POST | `/api/kernel/update` | 更新到指定版本（body：内核、版本、是否只经代理），返回进度事件流（`step`：update / restart / health / rollback；最后一条 `result`）；已在用这个版本时 422，已有一次更新在跑时 423 |
| POST | `/api/kernel/rollback` | 切回已安装的版本（body：内核、版本；不下载），返回进度事件流；没安装的版本返回 422 |
| GET / PUT | `/api/kernel/update-policy` | 更新策略（提醒、自动更新、空闲时段的开始 / 结束、连接数阈值、只经代理下载）和检查状态（上次检查时间、最新稳定版、检查失败原因、还没自动更新的原因）、服务器时区；PUT 保存后立即检查一轮，格式不对返回 422 |
| GET | `/api/kernel/update-history` | 最近 20 次更新历史（新的在前） |
| GET/POST/PUT/DELETE | `/api/exports[/:id]` | 导出链接（含上网方式、规则 `rules`、兜底 `matchTarget`、独立规则 `ownRules`） |
| GET | `/api/exports/main-rules?viaInbound=&withNodes=1` | 把主规则（工作副本）按上网方式换算成独立规则，不保存 |
| POST | `/api/exports/:id/reset-token` | 重置 token |
| GET | `/api/exports/:id/preview` | 导出预览（`?reveal=1` 显示完整节点） |
| GET / PUT | `/api/public-access` | 公网访问设置 |
| POST | `/api/public-access/test` | 公网可达检测 |
| GET | `/api/backup` | 下载数据库的一致快照（不含登录密码和内核 secret） |
| POST | `/api/backup/restore` | 导入备份（multipart 的 `file`）。检查不通过返回 422、什么都不改；通过后以事件流推送步骤（同应用，没有“记录版本”）和结果 |
| GET | `/api/traffic/groups?range=today\|7d\|30d` | 分组流量（D50）：`supported`（不支持时带 `reason`）、`since`、`total`、`ungrouped`、`groups`（`key`、`name`、`upload`、`download`、`removed`）；没有正在写入的部分也包含在内 |
| POST | `/api/login` / `/api/logout` | 登录 / 退出 |
| 白名单 | `/kernel/*` | 内核 Clash 兼容 API 反代 |
| GET | `/sub/:token` | 无需登录；局域网经 8080，公网经 8081 |
| POST | `/api/inbounds` | 新建入站（服务端生成 ID 和密钥） |
| PUT / DELETE | `/api/inbounds/:id` | 修改 / 删除入站；密钥传打码值表示不改 |
| POST | `/api/inbounds/:id/reset-key` | 重新生成密钥 |
| GET | `/api/inbounds/:id/share` | 带完整密钥的分享链接（页面二次确认后调用）和是否已应用 |
| GET / PUT | `/api/inbound-settings` | 入站对外地址（生成分享链接用） |

## 附录 B：用到的内核 API（mihomo）

| 方法 | 路径 | 用途 |
|---|---|---|
| PUT | `/configs?force=true` | 热加载（只由管理服务调用） |
| GET / PATCH | `/configs` | 读运行参数 / 改模式和日志级别 |
| GET / PUT | `/providers/proxies[/{name}]` | 查看 / 刷新订阅 |
| GET | `/providers/proxies/{name}/healthcheck` | 健康检查 |
| GET / PUT | `/providers/rules[/{name}]` | 查看 / 刷新规则集 |
| GET / PUT / DELETE | `/proxies/{group}` | 查看 / 切换 / 取消固定 |
| GET | `/proxies/{name}/delay`、`/group/{name}/delay` | 测速 |
| GET | `/rules` | 当前规则 |
| GET / DELETE | `/connections[/{id}]` | 连接 / 断开 |
| WS | `/traffic` `/logs` `/memory` `/connections` | 实时数据 |
| POST | `/configs/geo`、`/cache/fakeip/flush`、`/cache/dns/flush`、`/restart` | 维护 |
| GET | `/dns/query`、`/version` | DNS 查询、版本 |
