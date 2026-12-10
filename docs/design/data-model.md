# 数据模型与配置生效流程

## 数据模型

### 两层数据

- **工作副本**：网页编辑的对象（草稿）。修改只写这里，不影响运行中的内核。
- **已应用版本（Revision）**：每次应用成功生成一条，保存当时工作副本的完整快照。内核运行的永远是某个 Revision 的渲染结果。

### 实体

```ts
// ---- 工作副本 ----
Subscription { id, name, url, interval, filter?, enabled,
               viaGroup?,                  // 经哪个分组拉取订阅 → provider 的 proxy 字段
               dialerGroup?,               // 前置代理（链式）：节点先经这个分组连出 → provider 的 dialer-proxy
               kind?: manual,              // 手动订阅（[手动订阅](subscriptions.md)）；不填为远程订阅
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
               dns: 见[DNS](dns.md),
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

### 规则

- **引用一律用 ID**：分组成员、分组引用的订阅、规则目标、`viaGroup` 都存 ID，渲染时换成名称。改名只改一处。规则集被规则按**名称**引用（`RULE-SET,<name>`），改名时同步更新规则和 DNS 设置里的引用。
- **是否有未应用修改**：工作副本规范化后的哈希 ≠ 已应用 Revision 的 `snapshotHash`。改回原样自动视为无修改。
- **编辑时只做结构检查**（引用存在、`MATCH` 在最后、`mrs` 只用于 domain / ipcidr、正则合法、原始覆盖不越界、DNS 设置合法），明显错误当场拒绝；完整内核校验放到应用时。只拒绝**本次修改新引入**的错误。
- **丢弃修改**：用已应用 Revision 的快照覆盖工作副本。
- **回滚**：把目标 Revision 的快照载入工作副本，再走一次应用，生成新 Revision（“回滚到 #n”）。历史保持线性。应用失败时工作副本恢复为回滚前的草稿；回滚后订阅地址与运行版本不同且没有暂存内容时，旧的订阅缓存先备份再删除，由内核按新地址重新拉取。
- **provider 缓存路径固定**：订阅 `./providers/proxy/<订阅ID>.yaml`，规则集 `./providers/rule/<规则集ID>.<ext>`，用户不可改。删除订阅 / 规则集时在应用成功后删除缓存文件。
- **存储**：SQLite 单文件，权限 600。

## 配置生效流程

### 编辑（保存草稿）

```
保存一处修改（请求带 If-Match: workingVersion）
  → 版本不一致：409，前端提示刷新
  → 结构检查；失败 422，不写入
  → 写入工作副本，workingVersion + 1
  → 开启“保存即应用”：防抖 1 秒后触发应用
```

### 应用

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
