# 接口清单

## 管理服务 API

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

## 用到的内核 API（mihomo）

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
