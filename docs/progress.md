# Junction · 开发进度

- 相关文档：[设计文档](design.md) · [开发文档](development.md)（任务复选框） · [决策记录](decisions.md)
- 维护规则：每完成一段工作，在“进度日志”最上方追加一条；任务清单只在 `development.md` 里勾选，这里只引用，不重复列任务。

---

## 当前

| 项目 | 内容 |
|---|---|
| 阶段 | M3 进行中 |
| 当前迭代 | 无（下一个：M3-I5 出口地区探测） |
| 下一步 | M3-I5：出口地区探测与地区分组（M3 的最后一个迭代）；待合入 pre-release 的分支见日志里的“提交” |
| 阻塞 | 无 |
| 待确认 | 无 |

---

## 里程碑总览

| 里程碑 | 内容 | 状态 | 开始 | 完成 |
|---|---|---|---|---|
| M0 | 界面 demo | 已完成 | 2026-12-02 | 2026-12-02 |
| M1 | 最小可用（native 部署） | 已完成 | 2026-12-02 | 2026-12-02 |
| M2 | 配置编辑：分组、订阅、规则集、DNS、历史 | 已完成 | 2026-12-02 | 2026-12-03 |
| M3 | 运行时页面、出口探测、命中测试、高级页 | 进行中 | 2026-12-03 | — |
| M4 | 看门狗、备份导出 | 未开始 | — | — |
| M5 | macOS 桌面客户端 | 未开始 | — | — |
| M6 | sing-box 适配器与内核切换 | 未开始 | — | — |
| M7 | Clash 配置导出与公网访问 | 未开始 | — | — |
| M8 | docker 部署 | 未开始 | — | — |

状态取值：未开始 / 进行中 / 已完成 / 暂停。

---

## 进度日志

日志格式（每个迭代一条）：

```
### YYYY-MM-DD · M1-I3 工作副本存储与乐观锁
- 范围：做了什么；明确没做什么
- 测试：单元测试 N 个全部通过；覆盖率 store 85%；集成 / 端到端测试结果
- 结论或遇到的问题
- 提交：<commit 短哈希>
```

“当前迭代”在开始时填写目标、范围、不做什么、验收标准，完成后清空并写入日志。

### 2026-12-03 · 修复：对话框在手机上超出屏幕，保存按钮点不到

- 现象：各处对话框的宽度是写死的（新增规则 520px、添加订阅 640px 等），手机屏幕（约 412px）上左右被截掉，“保存”按钮落在屏幕外。做 M3-I5 的探测对话框时在手机截图里发现的，规则页的对话框早就如此；端到端用例没发现是因为 Playwright 会自动把按钮滚动到可见位置。
- 修复：全局样式限制对话框宽度不超过屏幕宽度减 24px、抽屉不超过屏幕宽度（`web/src/styles.css`），各处对话框不用逐个改。
- 测试：新增手机布局用例（桌面跳过）：规则对话框、应用对话框、分组抽屉的左右两边都在屏幕内，保存按钮点得到并能保存成功。去掉修复时这个用例失败（对话框 520px），加上后通过；截图确认手机上取消、保存按钮都在屏幕内。
- 提交：见本分支

### 2026-12-03 · M3-I4 规则命中测试

- 范围：`POST /api/rules/test`（`host`、`port`，端口不填按 443）：经内核的代理端口（以内核实际监听的为准，原始覆盖可以改 mixed-port）对目标发起 CONNECT，读出内核匹配的规则和出口链路，测完立即断开。结果分连接成功、已拒绝、连接失败三种，并对应回已应用配置里的规则（跳过停用的，序号与页面一致）。结果从连接表和内核日志两处读（决策 D38）：连接表里的出口链路是完整的；被拒绝、拨号失败的靠日志。实现在 mihomo 适配器里（`kernel.Matcher`，可选能力），管理服务为此订阅内核的日志 WebSocket。规则页顶部的命中测试接入：输入域名或 IP（可带端口），显示状态、命中的规则（可定位到那一行）和出口；有未应用的修改时提示测试不包含它们。没做：内核日志级别高于 info 时失败和被拒绝的结果读不到（页面说明原因）；sing-box（M6）不支持。
- 发现：① 内核先回 200 再连目标，被拒绝的连接也登记进连接表（链路是 REJECT，一瞬就没了），拨号失败的连接不登记——起初以为被拒绝的都读不到，是集成测试纠正的；② 日志里的出口名常带空格（如“香港 01”），不能按空格切分，按来源地址的位置切；③ 关闭日志订阅时按 WebSocket 协议要等对方回关闭帧（最多 5 秒），改为直接断开。结论写入设计文档第 17 节。
- 测试：`kernel/mihomo` 新增日志解析、规则对应、以及用假内核（假的代理端口 + 连接表 + 日志 WebSocket）覆盖连接成功、被拒绝、拨号失败、只有日志、没有任何记录、代理端口拒绝、连不上、订阅不上、调用方取消、超时 10 种情况，覆盖率 95.0%；`httpapi` 新增地址校验和接口行为（对应规则、默认端口、IPv6、422 / 502、需要登录），覆盖率 90.2%；集成测试用真实 mihomo 验证连接成功、被域名规则拒绝、被端口规则拒绝、出口拨号失败四种结果都能读出来并对应回规则。Vitest 新增 2 个（输入解析），共 68 个通过；页面级 e2e 新增 1 个（桌面 + 手机）：连接成功并定位到规则、被端口规则拒绝、域名解析不了时连接失败但命中的规则读得出来、输入不合法当场提示。
- 提交：见本分支

### 2026-12-03 · M3-I3 设置页接入、撤掉 zashboard

- 范围：设置页接入。临时改运行模式和日志级别（`PATCH /configs`，页面上标出哪些是临时的，内核重启后恢复）；更新 GeoIP / GeoSite；清 fake-ip / DNS 缓存（不是 fake-ip 模式时置灰并说明）；DNS 查询（结果表、fake-ip 标记、状态码翻译）；界面主题。重启内核放在“危险操作”里，过两道确认后经内核的 `POST /restart` 重新执行，页面等它恢复再刷新。内核切换和在线更新置灰，分别注明 M6、M4。撤掉 zashboard：不再托管 `/ui/`，删除下载脚本、`deploy/ui.lock`、Makefile 和 CI 里的相关步骤以及占位页的入口，占位页只剩导出（M7）。没做：内核在线更新界面（M4）、切换内核（M6）；更新 Geo 要访问外网，端到端环境没有覆盖，只验证了入口可用。
- 发现：① 内核的 `/dns/query` 直接问上游、不查 hosts，端到端环境加了一个最小的 DNS 应答器（A 查询一律回答 127.0.0.1），用例把它配成内核的 DNS 上游；② 重启期间页面的定时读取要停掉，否则内核不通的那一两秒会产生 502，重启结束再读一次。
- 测试：Vitest 新增 5 个（等内核恢复、DNS 查询接口、记录类型和状态码翻译、fake-ip 网段判断），删除 2 个（zashboard 地址），共 66 个通过；`test/e2e/harness` 新增 DNS 应答器的单元测试。页面级 e2e 新增 3 个（桌面 + 手机）：临时改运行模式和日志级别立即生效、概览页跟着变；重启内核要两道确认，重启后临时参数恢复为配置里的值、流量照常；DNS 查询经内核上游解析、清缓存、未接入的功能置灰并说明原因。原来“占位页打开 zashboard”的用例改为断言 `/ui/` 返回 404。完整 `make e2e`：42 个通过、20 个按设计跳过；全量 `go test -race ./...`、`-tags integration`、前端 typecheck 通过；截图检查桌面、手机、深色主题，无控制台错误。
- 提交：见本分支

### 2026-12-03 · M3-I2 代理页、运行规则页接入

- 范围：代理页和运行规则页从演示数据改为读取内核的真实状态，后端没有新增接口（都走已有的 `/kernel/*` 白名单和订阅、规则集接口）。`web/src/api/kernel.ts` 新增视图转换和调用：分组按已应用配置的顺序排列（跳过内核自动生成的 GLOBAL），选项区分分组 / 内置 / 节点，当前选择逐层展开到实际出口；切换（`PUT /proxies/{分组}`）、固定和取消固定、整组测速（`/group/{分组}/delay`）、单节点测速、订阅健康检查。运行规则的类型和内容用页面上的写法，目标和命中次数来自内核。代理页 10 秒刷新一次，运行规则页 3 秒；手机宽度下运行规则页不渲染次要列（序号、最近命中，规则集的类型 / 来源 / 更新时间），四列不用横向滚动。没做：设置页（I3）、规则命中测试（I4）。
- 发现：① 内核的 `/proxies` 里没有订阅节点（节点在 `/providers/proxies` 下，单节点测速是 `/providers/proxies/<订阅>/<节点>/healthcheck`），最初按 `/proxies` 取节点，延迟一直显示“—”，改为从订阅接口取；② 整组测速会取消 url-test / fallback 分组的固定，按钮上加了提示；③ 内核会保留同名分组上次的选择（`store-selected`），用例先切回 DIRECT 再测；④ 操作后的刷新和定时刷新撞车时刷新被跳过，页面会多显示几秒旧数据，改为读取期间又来了请求就在读完后再读一次；⑤ 用样式隐藏表格列会让列宽表和单元格错位，次要列改为不渲染；⑥ 连接页（I1）在手机宽度下有同样的问题，单独开修复分支。内核行为写入设计文档第 17 节。
- 测试：Vitest 新增 12 个（合并订阅节点、按测速地址取延迟、分组顺序与选项、测速地址的优先级、选择链、规则对齐与兜底、测速接口的路径和错误处理），共 63 个通过；端到端环境新增测速地址 `/generate_204`。页面级 e2e 新增 2 个（桌面 + 手机）：切换分组的选择后流量经订阅节点、固定 / 取消固定、整组测速出延迟、订阅更新和健康检查；运行规则页列出规则和内核统计的命中次数（再发两个请求后增加）、规则集条目与立即更新。完整 `make e2e`：36 个通过、20 个按设计在手机上跳过；全量 `go test -race ./...`（`apply` 90.9%、`httpapi` 89.7%、`kernel/mihomo` 96.8%、`subscription` 96.3%）、`-tags integration`、前端 typecheck 通过；截图检查桌面、手机、深色主题，无控制台错误。
- 提交：见本分支

### 2026-12-03 · 修复：集成测试只等内核 API 就发请求，偶发连接被关闭或被拒

- 现象：CI 上 `TestHotReloadKeepsConnections` 偶发失败（CONNECT 返回 200 后第一次收发就 EOF），另一次是 `TestHotReloadBadGroupFilter` 连代理端口时 connection refused。本地把前一个用例循环 1500 次复现 3 次。
- 原因：内核启动时先起 API 服务、再应用配置；代理端口开始监听之后、转发通道打开之前，经代理端口的连接会被直接关闭，连规则匹配都不进。集成测试只等到 API 能应答就开始发请求，偶尔撞上这个窗口。不是热加载的问题：失败发生在热加载之前，起初把行号看错了。
- 修复：`startKernel` 等内核真正开始转发再返回。经代理端口访问内核自己的 API 端口，隧道里有应答，或者本次启动后内核日志里出现这条连接的匹配记录（兜底规则可能拒绝它）才算就绪；日志是追加写的，只看这一次启动之后新写的部分。另给 `TestHotReloadKeepsConnections` 补了失败时的现场输出：内核是否还在、内核日志、`/connections` 里来自该本地地址的连接。
- 测试：修复后该用例本地循环 3000 次、连同 `TestStoreSelected` 再跑 60 次都没有失败；全量集成测试通过。结论写入设计文档第 17 节。
- 提交：见本分支

### 2026-12-03 · 分支更新后自动打包发版（决策 D37）

- 范围：发版并入 CI（`.github/workflows/ci.yml`，删除 `release.yml`）：全部检查通过后，推送 `pre-release` 发测试包（`v<版本>-rc.N`），推送 `main` 发正式包并把 `pre-release` 更新到这次发布的提交；手动推 `v*` 标签、手动触发（可指定版本号或只构建不发布）保留。新增 `scripts/next-version.sh`（版本号自动递增：重跑沿用、已是正式版的提交不打包、浅克隆报错）和 `scripts/sync-pre-release.sh`（能快进就快进，否则把 main 合并回去），规则和分支流程写入开发文档 8.4 节与 `AGENTS.md` 第 8 节。没做：Release 说明的起点仍是上一个标签；`install.sh` 带登录从私有仓库下载。
- 测试：`go test -race ./scripts/` 18 个用例通过（版本号 13 个：无标签、小版本递增、版本序比较、重跑沿用、rc 序号按数值递增、正式版之后从 rc.1 开始、重跑旧的运行不产生新版本号、浅克隆、未知分支；同步 5 个：快进、合并回去、新建、已是最新、冲突时不改动远程）。本地模拟工作流步骤：算版本号在推送 `pre-release` / `main`、推标签、手动触发下的输出，不合规的版本号被拒绝；发布在没有残留、残留草稿、已发布三种状态下的行为（用假的 `gh`）。没有页面、接口和代理行为的变化，未新增端到端用例。
- 提交：见本分支

### 2026-12-03 · 修复：经分组拉取严格走所选分组（决策 D36）

- 现象：测试机上给规则集设置“经分组拉取”后，预下载仍然超时。内核日志：请求经代理端口进入后 `match Match using DIRECT`，因为运行中的规则只有直连，经代理端口并不会走所选分组。
- 修复：内核适配器新增 `GroupDialer`：分组在运行中时按内核 `/proxies` 逐层找到当前节点（url-test 的当前选择等），没生效时按配置顺序选第一个可用出口；节点配置从订阅缓存读出，用 mihomo 的出站代码拨号；DIRECT 直连、REJECT 报错。订阅预检和规则集预下载都改为用它，`subscription.Fetcher` 改为接收拨号函数；失败信息带实际链路（如「经「代理 → 自动 → 香港 01」拉取：…」）。内核 API 404 可识别（错误信息不变）。
- 测试：`kernel/mihomo` 96.8%（按内核选择逐层解析并经节点真实拨号、DIRECT / REJECT / 缓存缺节点、未生效分组的静态选择与 filter / exclude-filter、内核不可达）、`subscription` 96.3%、`apply` 90.9%、`httpapi` 89.7%；e2e 新增“规则全是直连时，规则集仍经所选分组的节点下载”（假节点连接数增加），全部 32 个通过；全量 `go test -race ./...` 通过。
- 提交：见本分支

### 2026-12-03 · 修复：远程规则集下载慢拖住热加载（决策 D35）

- 现象：测试机上添加远程规则集 `geosite-cn`（github.com）后应用卡在热加载，最终“热加载失败：无法连接内核 API”，恢复上一版时也超时。原因：mihomo 的 rule provider 没有缓存时在热加载里同步下载，测试机直连 GitHub 时好时坏，超过 15 秒热加载超时。
- 修复：应用时由管理服务预下载没有缓存（或地址变了）的远程规则集写进缓存（`subscription.Fetcher.Download`，直连经 DirectDialer、经分组拉取时走运行中内核的代理端口，并发下载、全部成功才写入、加载失败时撤回）；下载失败在“写入订阅缓存、下载规则集”一步报错并定位到规则集，提示设置经分组拉取，弹窗标题显示“下载失败”。适配器的 `RuleSetCache` 同时返回下载地址，业务代码不读内核专属字段。热加载失败后恢复上一版时等待 4 倍超时。
- 测试：`apply` 91.1%（新增预下载、已有缓存不下载、换地址重下、失败定位且不加载、加载失败撤回缓存）、`subscription` 96.0%（Download：正常 / 空 / 网页 / 404 / 经代理）；e2e 新增“远程规则集下载不到 → 下载这一步失败并定位、运行中的配置不变”，全部 31 个通过；全量 `go test -race ./...`、`-tags integration`、前端 typecheck / Vitest 通过。
- 提交：见本分支

### 2026-12-03 · 修复：订阅预检把标成 text/html 的正常订阅误判为网页

- 现象：测试机上添加 JMS 订阅，预检报“返回内容是网页（HTML）”。原因：JMS 的订阅接口一律以 `Content-Type: text/html` 返回（正常订阅内容也是），预检按响应头判定为网页。
- 修复：只按内容判断（以 `<!doctype` / `<html` 开头才算网页），与内核拉取时不看 Content-Type 的行为一致；补了复现用例（内容是订阅、响应头是 text/html 时应通过）。
- 测试：`subscription` 95.3%，`httpapi`、`apply` 回归通过。
- 提交：见本分支

### 2026-12-03 · M3-I1 实时数据：概览、连接、日志

- 范围：M3 拆成 5 个迭代（见开发文档；高级页已在 M2-I4 完成）。新增 `web/src/api/kernel.ts`：经 `/kernel/*` 的 WebSocket（`/traffic`、`/memory`、`/connections`、`/logs?level=`），断线按 1s、2s… 最长 10s 退避重连；连接快照按两次推送的字节差算速率，消失的连接移到“已关闭”；日志按页面选择的级别订阅。概览（速率、累计、内存、连接数、内核状态取自 `/configs`、设备流量、分组当前选择取自 `/proxies`）、连接（筛选、断开单条 / 全部、详情）、日志页接入；登录后由布局启动实时数据。e2e 环境新增 `POST /hold`（经内核保持一条连接）。没做：设备名（只显示来源 IP）、内核运行时长（内核接口不提供）。
- 发现：内核自己拉订阅 / 规则集的连接也出现在 `/connections` 里，来源地址为空，页面显示“—”。
- 测试：Vitest 新增 6 个（连接合并与速率、日志级别、ws 地址、重连退避），共 51 个通过；页面级 e2e 新增 2 个（连接出现 → 断开 → 已关闭、请求出现在实时日志 + 概览显示运行中），全部 30 个通过；`go vet`、`gofmt` 通过。
- 提交：见本分支

### 2026-12-03 · M2-I5 历史与回滚（M2 完成）

- 范围：`store.Revisions` 版本列表；接口 `GET /api/revisions`、`GET /api/revisions/{id}`（按当前内核重新渲染并打码，不返回存着的原始配置）、`GET /api/revisions/{id}/diff?base=`、`POST /api/revisions/{id}/restore`（If-Match，载入草稿后走应用流程，消息“回滚到 #n”，失败时恢复原草稿）；应用流程抽出 `streamApply` 供应用与回滚共用；写缓存时如果订阅地址与运行版本不同且没有暂存内容（例如回滚后），先备份再删除旧缓存，避免内核继续用旧地址的节点。历史页接入：版本列表、条目差异、YAML 差异（对比上一版本 / 运行中的版本）、完整配置、回滚。占位页用例改为「导出」页（M7）。没做：版本清理策略。
- 测试：`httpapi` 89.5%、`store` 84.4%、`apply` 91.3%；页面级 e2e 新增“历史：查看差异 → 回滚 → 新版本、草稿回到旧值、内核生效”，全部 27 个通过。全量 `go test -race ./...`、`-tags integration`、前端 typecheck / Vitest（45）通过。
- 提交：见本分支

### 2026-12-03 · M2-I4 通用设置、原始覆盖、预览

- 范围：`check` 新增原始覆盖检查（mihomo：YAML、顶层映射、不能写受管键并定位到行；sing-box：JSON 对象、不能写 outbounds / route.rules / rule_set / final）、国内判定只能引用域名类规则集；mihomo 渲染深度合并原始覆盖（对象递归、数组替换、受管键一律跳过）；接口 `PUT /api/raw-overrides/{kernel}`、`POST /api/preview`（草稿渲染 + 检查结果）；订阅预检 UA 读取已应用覆盖的 `global-ua`。高级页接入：通用设置表单、原始覆盖编辑、实时预览与检查都由服务端计算；TUN 变化提示对比已应用版本；sing-box 预览置灰（M6）。`test/system/dns.sh`。没做：sing-box 渲染（M6）。
- 发现并修复：预览时原始覆盖写了 `rules`，合并后替换了生成的规则段，行号映射越界导致管理服务 panic；渲染时改为不合并受管键（有用例复现）。
- 测试：`check` 99.5%、`kernel/mihomo` 98.3%（golden 因 full.json 原有的 `log-level: debug` 覆盖开始生效而更新，真实 `mihomo -t` 通过）、`httpapi` 90.1%；页面级 e2e 新增 3 个（改日志级别 → 应用 → 内核生效、原始覆盖越界被拦 / 合法覆盖出现在预览并应用、DNS 监听非法不能保存），全部 26 个通过；测试机 `dns.sh` 7 项通过。全量 `go test -race ./...`、`-tags integration`、`make e2e` 通过。
- 提交：见本分支

### 2026-12-03 · M2-I3 规则集

- 范围：`internal/inline`（手动规则集逐行校验并定位到行：domain / ipcidr / classical 各自的写法、端口与范围、regexp2 正则、no-resolve；计数；mihomo payload，渲染改用它）；`check` 新增规则集检查（名称为空 / 重复 / 含逗号、类型、来源、mihomo 地址与格式、mrs 只用于 domain / ipcidr、间隔、拉取分组、手动条目）；接口：新增、修改（改名同步规则与 DNS 国内判定里的引用）、删除（被规则或 DNS 引用时 422）、状态（内核里的条目数和更新时间、已应用列表）、立即更新；内核适配器新增规则集刷新 / 状态 / 缓存路径；应用成功后删除已删除或换了格式的远程规则集缓存。规则集页接入（新增时可同时添加 RULE-SET 规则）。没做：sing-box 地址的校验与翻译（M6）。
- 发现：内核拉取规则集也按规则分流，规则集地址被自己的规则拒绝会拉取失败（设计文档第 17 节）；测试环境假服务器补上空闲超时。
- 测试：`inline` 覆盖率 100%、`check` 99.5%、`httpapi` 89.8%、`apply` 91.7%；页面级 e2e 新增 2 个（手动规则集写错一行被定位不能保存 → 修正 → 同时添加规则 → 应用 → 流量命中；远程规则集内核拉取 → 条目数 → 立即更新 → 改名同步规则引用），全部 23 个两轮通过。全量 `go test -race ./...`、`-tags integration`、`make e2e` 通过。
- 提交：见本分支

### 2026-12-03 · M2-I2 订阅

- 范围：`internal/subscription`（按 mihomo v1.19.34 的方式解析：Clash YAML → base64 / 分享链接，filter 语义一致，节点用 `adapter.ParseProxy` 校验；预检：UA `clash.meta/<内核版本>`、直连经 `internal/dialer`、经分组拉取走内核代理端口，HTTP 错误 / 网页 / 0 个节点 / filter 后 0 个 / 超时都翻译成中文）；迁移 003 暂存表；接口：预检、新增 / 修改（新地址必须预检通过，打码地址原样提交视为未改）、删除（被分组引用 422，同时删暂存和地区记录）、显示真实地址、状态（待应用类型、内核里的节点数 / 流量 / 到期、预检节点数）、立即更新、分组节点预览；丢弃修改清空暂存；`check` 新增订阅检查（名称、地址、间隔、filter、拉取分组存在）。应用流程：新增“写订阅缓存”步骤（失败时恢复旧缓存）、成功后清理暂存和已删除订阅的缓存、让内核重新拉取并核对节点数（一致 / 不一致 / 0 个附回滚 / 拉取失败，D11 只提示）。`junction init` 预建缓存目录。订阅页、分组节点预览接入。没做：`global-ua` 覆盖（I4）、出口探测（M3）。
- 实测：T1 订阅缓存场景——已写缓存热加载 12 ms，没有缓存时热加载要等订阅服务器（2 s），期间拒绝新连接（设计文档第 17 节）。测试机：内核（root）重新拉取写入的缓存能被管理服务换地址时覆盖。
- 依赖：引入 `github.com/metacubex/mihomo v1.19.34`（与内核同版本），禁用 CGO 交叉编译 armv7 / amd64 正常；管理服务二进制约从 19 MB 增到 45 MB（协议实现随解析代码一起带入）。
- 测试：`subscription` 覆盖率 95.2%、`apply` 91.5%、`httpapi` 89.9%、`check` 100%、`store` 83.9%；页面级 e2e 新增 2 个（预检 404 / 网页 / 正常 → 分组预览 → 应用 → 节点数一致 → 流量经过订阅节点 → 订阅页显示流量 → 立即更新；编辑不改地址无需预检、显示地址需确认），全部 21 个两轮通过；测试机 `native-install.sh` 40 项通过。修正：CI 偶发的“重启后保留选择”失败（停内核改 SIGTERM，单独提交）。全量 `go test -race ./...`、`-tags integration`、`make e2e` 通过。
- 提交：见本分支

### 2026-12-02 · M2-I1 分组

- 范围：M2 拆成 5 个迭代写入开发文档。分组接口 `POST /api/groups`（服务端生成 ID）、`PUT /api/groups/{id}`、`DELETE /api/groups/{id}`（被分组 / 规则 / 订阅或规则集的拉取分组引用时 422 并列出引用）、`PUT /api/groups/order`；`check` 新增分组检查（名称为空 / 重复 / 与内置出站重名、类型、成员与订阅存在、不能引用自己、空分组、filter 与 exclude-filter 按内核同款 regexp2 校验（支持反引号分隔多条）、测速地址与参数）。分组页接入：新增 / 编辑 / 删除 / 拖动排序；节点预览改为提示（I2 提供），出口地区探测置灰（M3）；前端正则预检改为只提示不阻止保存（浏览器不认识 `(?i)` 等 regexp2 写法）。没做：节点预览、出口探测。
- 发现并修复：保存时 `edit` 只浅拷贝了工作副本，原地修改分组会让“修改前”的快照一起变化，导致新引入的错误检查不出来（规则、通用设置是整体替换所以之前没暴露）；改为深拷贝（`model.Clone`），分组接口用例可复现。
- 测试：`check` 覆盖率 100%、`httpapi` 90.5%、`model` 97.7%；Vitest 45 个；页面级 e2e 新增 2 个（新增分组 → 规则引用 → 应用、被引用不能删 / 未引用可删、拖动排序），全部 19 个连续两轮通过。全量 `go test -race ./...`、`-tags integration`、`make e2e` 通过。
- 提交：见本分支

### 2026-12-02 · M1-I14 系统级端到端（native 旁路由 + TUN）

- 范围：`PUT /api/base-settings`（从 M2 提前，只有接口、页面仍在 M2），`check` 补通用设置的结构检查（端口、日志级别、DNS 模式 / 监听 / fake-ip 网段 / 上游 / 引导 DNS 必须是 IP / 国内判定引用的规则集、TUN 协议栈、排除 uid），同样只拒绝新引入的错误。`test/system/transparent.sh`（见开发文档 9.3）。安装脚本：检测到 FORWARD 默认 DROP（docker）时提示。
- 实测（测试机 Ubuntu 24.04，mihomo v1.19.34）：T3 通过；开 / 关 TUN 经热加载生效；局域网设备（网络命名空间）DNS 被劫持到 fake-ip、按规则直连和拒绝；TUN 下连续 5 次应用，网卡不重建、设备 6 MB 限速长下载不断；关闭 TUN 后本机恢复直连。发现 docker 的 FORWARD DROP 会挡住设备流量。一次开 TUN 后约 2 分钟新 SSH 连接失败、随后自行恢复，复测（TUN 下 5 次热加载期间 ping 120 次、新建 SSH 22 次）零失败，未复现，记入设计文档第 17 节。
- 测试：`check` 覆盖率 100%（新增 12 个通用设置用例）、`httpapi` 88.1%；`transparent.sh` 14 项全部通过，测试机清理干净（路由规则、TUN、定时器、用户都已恢复）；`native-install.sh` 34 项此前已通过。全量 `go test -race ./...`、`-tags integration`、`make e2e` 通过。
- M1 完成。没做（按计划在后续里程碑）：其余配置页面（M2）、运行时页面（M3）、`dns.sh` 的国内真实 IP / 泄漏检测（M2 随 DNS 设置页）、小主机复验（可选）。
- 提交：见本分支

### 2026-12-02 · M1-I13 native 部署

- 范围：`deploy/common/kernel-run`（读 `kernel.active` 后 exec 内核）；`deploy/native`：`junction-init` / `junction-kernel` / `junction` 三个 unit（管理服务与 init 以 junction 运行并加固；内核 root、不依赖管理服务）、polkit 规则（只放行内核 unit 的 start / stop / restart / reload）、sudoers 退路、`junction.env.example`、`install.sh`（检查环境、下载校验或本地包、建用户与目录、按版本放内核、写环境变量、记录并修改 ip_forward / resolved、装 unit 与授权、设密码、启动；再次运行即升级）、`uninstall.sh`（恢复宿主机设置，默认保留数据，`--purge` 全删）；`scripts/package.sh` 打包，发版流程改用它（含内置 zashboard）。控制器：D-Bus 因权限被拒时改用 `sudo -n systemctl`（sudoers 退路）。没做：`junction-kernel-update@.service`（M4）、docker（M8）。
- 发现并修复：升级时 `restart junction-init` 会因内核 `Requires` 它而连带重启内核，改为 `start`；卸载保留数据后重装不应再要求输入密码；macOS 打的包带扩展属性，Linux 解压报警告，打包时去掉。
- 测试：`controller` 覆盖率 91.8%（新增 sudo 退路成功 / 两条路都失败 / 非权限错误不退回）；测试机系统级 `native-install.sh` 34 项全部通过（含 T8）；`controller-systemd.sh` 通过（无权限用户的报错同时说明 polkit 和 sudoers）。全量 `go test -race ./...`、`make e2e` 通过。
- 提交：见本分支

### 2026-12-02 · M1-I12 junction init / password

- 范围：`junction init`：建数据目录与 `kernel.active`、生成内核 secret、写初始工作副本（全部直连；TUN 默认关闭、DNS 用国内 DoH，决策 D34）、渲染 + `mihomo -t` 校验后写配置并记为版本 #1（内核此时还没启动，不热加载）；已初始化时配置文件丢失按已应用版本重写、内容不一致只提示；可重复执行。`exclude-uid` 自动带上执行者自身 uid（渲染已有，本迭代测试覆盖）。`junction password`：终端上输入两次不回显，或从标准输入读一行；bcrypt 保存。没做：启动时“磁盘配置与已应用版本不一致”的导入 / 覆盖界面（先只在 init 时提示）。
- 测试：`cmd/junction` 覆盖率 77.1%（入口包，含 serve / init / password 的错误路径）；init 首次、重复执行不变、配置丢失重写、被改过只提示、校验失败不写文件、uid 注入；集成测试：初始配置通过真实 `mihomo -t`；端到端：真实二进制 init → 删配置后 init 重写 → password → serve 登录看到版本 #1。全量 `go test -race ./...`、`-tags integration`、`make e2e` 通过。
- 提交：见本分支

### 2026-12-02 · M1-I11 /kernel/* 白名单反代 + zashboard

- 范围：`internal/kernelproxy`：按设计文档 13.2 节白名单放行（含 WebSocket 升级），其余 403；`PATCH /configs` 只允许 `mode`、`log-level` 及合法取值；注入 secret、去掉浏览器 Cookie；内核不通返回 502 并说明原因。`serve` 把 `/kernel/*` 挂在登录校验之后。zashboard v3.30.0（无字体包，sha256 锁定在 `deploy/ui.lock`，`scripts/fetch-zashboard.sh` 下载校验）内嵌在 `/ui/`；运行时页面的占位增加“在 zashboard 中查看”，URL 参数预填后端为本站 `/kernel`。没做：自研运行时页面（M3）。
- 测试：`kernelproxy` 覆盖率 100%（35 个放行 / 拦截路径、PATCH 过滤 7 种、WebSocket 双向转发且不带 Cookie、内核不通）；`cmd/junction` 未登录 401、登录后 502、`PUT /kernel/configs` 403。端到端新增 2 个：真实 junction + mihomo 上的白名单与 PATCH 过滤（`mode` 改为 global 生效）；从占位页打开 zashboard 并成功经反代取到 `/proxies`。Vitest 43 个。全量 `go test -race ./...`、`-tags integration`、`make e2e`（17 个通过）通过。
- 提交：见本分支

### 2026-12-02 · M1-I10 规则页接入后端

- 范围：后端 `junction serve`（读 `settings.kernel_secret`，组装 mihomo 适配器、应用流程、`/api` 和内嵌前端）、`internal/webui`（`make web` 把构建产物拷进去，入口页不缓存、资源长期缓存）、`GET /api/kernel`（当前内核与版本）。前端新增 `api/http.ts`、`api/server.ts`；全局状态改为从管理服务读取；规则页的新增 / 编辑 / 启停 / 删除 / 批量 / 拖动排序都整体提交 `PUT /api/rules`；登录页去掉演示密码，401 自动回登录页；顶栏显示真实内核版本与运行状态，去掉演示数据重置。按用户决定，未接入的页面（分组、订阅、规则集、历史、高级 → M2；导出 → M7；运行时页面 → M3）显示“尚未接入”占位；命中测试置灰并说明 M3 接入。端到端环境 `harness/cmd/e2e-env`（真实 junction + mihomo，控制端口重置数据）。没做：write-cache 步骤（M2，应用弹窗里该步骤目前会直接显示为完成）、其余页面。
- 发现并修复：“已登录”提示原先存在 `sessionStorage`，新开标签页即使 Cookie 有效也会被送回登录页，改为 `localStorage`（并发编辑用例发现）。
- 测试：`cmd/junction` 覆盖率 84.8%、`webui` 92.3%、`httpapi` 87.8%；Vitest 41 个（新增接口层 11 个：事件流解析、错误映射、401 跳转、应用流程、规则列表计算）。页面级端到端 15 个（桌面 + 手机）：登录 / 密码错误 / 退出 / 未登录跳转 / 会话失效、占位页、新增规则 → 应用失败定位到行 → 修正应用 → 流量命中、批量停用 / 差异 / 丢弃、拖动排序、两个标签页并发 409、手机卡片列表，连续两轮稳定通过；截图检查桌面、手机、深色主题无控制台错误。全量 `go test -race ./...`、`-tags integration`、`make e2e` 通过。
- 提交：见本分支

### 2026-12-02 · M1-I9 /api

- 范围：`internal/httpapi`：登录 / 退出（bcrypt 密码存 `settings` 表，内存会话 30 天，HttpOnly Cookie）、`state`、`working`、`applied`、`diff`、`PUT rules`（If-Match、按顺序重新编号、ID 唯一、只拒绝新引入的结构错误）、`discard`（If-Match）、`validate`、`apply`（SSE：每步 `step` 事件 + 最后一条 `result`，应用中直接 423；页面断开也会把这次应用做完）、`preview`（打码）、`state/auto-apply`；统一错误格式与 400 / 401 / 404 / 409 / 422 / 423 / 503。`store` 新增迁移 002（`settings`）、`Setting` / `SetSetting` / `SetAutoApply`；`Applier.Validate`（只校验不应用）。没做：`junction password` 命令（I12）、其他实体的编辑接口（M2）、登录限流。
- 测试：`httpapi` 覆盖率 87.5%（401 / 伪造会话 / 会话过期、409、422、423、503、SSE 事件顺序与结果、所有读接口不含订阅地址明文）；`apply` 91.4%、`store` 81.5%。全量 `go test -race ./...`、`-tags integration`、`make e2e`、前端 typecheck / Vitest 通过。页面尚未接入，页面级端到端在 I10 补。
- 提交：见本分支

### 2026-12-02 · M1-I8 apply

- 范围：`internal/atomicfile`（临时文件 + fsync + rename + 目录 fsync）；`kernel.Adapter` 接口与 `kernel/mihomo.Adapter`（渲染 + `-t` 校验 + 热加载）；`internal/apply.Applier`：全局锁（应用中返回 `ErrBusy`）、哈希未变返回“无修改”、渲染 → 同目录临时文件校验（错误定位到条目，返回 `*InvalidError`）→ 原子替换正式配置 → 热加载（超时用同一份配置重试一次；明确失败或重试失败则恢复上一版文件再加载；首次应用失败删除新文件）→ 记录版本；每步开始 / 结束各发一个事件。没做：write-cache（M2）、不兼容检测（M6）、启动时磁盘配置核对（I12）、API（I9）。
- 实测：T2 完成（测试机，TUN 段不变时热加载不重建网卡，改 MTU 会重建）。新发现：mihomo 热加载期间隧道暂停，新建连接被直接关闭、已建立连接不受影响（源码确认 + 本地实测，每次 3～4 ms）；结论和影响写入设计文档第 17 节，流量级用例按“已建立连接零失败”断言，新连接失败次数只记录。
- 测试：`apply` 覆盖率 90.8%、`atomicfile` 84.0%、`kernel/mihomo` 97%+；单测覆盖成功、无修改、渲染 / 校验失败、超时重试成功、重试仍超时恢复、明确失败恢复、恢复后加载也失败、首次应用失败、并发被拒、应用期间的编辑留待下次。流量级 e2e（真实 mihomo）：连续 20 次应用长连接零失败（3 轮）；拦截规则生效 → 坏规则定位到条目且运行配置不变 → 修正后恢复。全量 `go test -race ./...`、`-tags integration`、`make e2e`、前端 typecheck / Vitest 通过。
- 提交：见本分支

### 2026-12-02 · 修复：Linux amd64 的 mihomo 改用 compatible 版

- 问题：在测试机（QEMU 虚拟 CPU，只到 x86-64-v2）上，`kernels.lock` 指定的 `mihomo-linux-amd64-v1.19.34.gz` 报“only be run on AMD64 processors with v3 microarchitecture support”无法启动；不支持 AVX2 的小主机同样受影响。
- 修复：amd64 改用 `mihomo-linux-amd64-compatible`（决策 D32），更新 `kernels.lock` 的 sha256 和 `fetch-kernels.sh` 的文件选择；sing-box amd64 在测试机上运行正常，不改。
- 测试：`fetch-kernels.sh amd64` 下载校验通过；下载的 mihomo 在测试机上运行正常；本机 darwin 下载不受影响。

### 2026-12-02 · M1-I7 controller + 热加载客户端

- 范围：`internal/controller`（`KernelController`：`Status` / `Reload` / `Restart`；systemd 实现经 `go-systemd` D-Bus，每次操作新建连接、等待任务结果，权限不足 / unit 不存在 / 任务失败 / 超时翻译成中文）；`kernel/mihomo.Client`（`PUT /configs?force=true`、`GET /version`，secret、超时、错误翻译）；`test/system/controller-systemd.sh`。没做：`Switch`（M6）、s6（M8）、polkit 规则（I13）、apply（I8）、T2。
- 实测（本地 mihomo v1.19.34 darwin/arm64，不开 TUN）：T1（无订阅）热加载约 2 ms、长连接不断；T4 选择在热加载和重启后保留；T6 `mixed-port` 可热加载；分组非法正则经热加载时请求被断开但内核不退出、仍按旧配置转发。测试机（Ubuntu 24.04，systemd 255）：重载不换 PID、重启换 PID，无授权用户立即得到权限提示。结论写入设计文档第 17 节。
- 测试：`controller` 覆盖率 98.1%、`kernel/mihomo` 98.0%；集成测试（真实 mihomo）热加载后规则生效 + 上述实测；测试机 systemd 集成测试通过，临时 unit 已清理。全量 `go test -race ./...`、`-tags integration` 通过。无用户可见变化，未新增端到端用例。
- 提交：`380cf86`

### 2026-12-02 · M1-I6 内核校验

- 范围：`kernel/mihomo.Validator`（`mihomo -t -d <共享目录> -f <配置>`，默认 30 秒超时，执行函数可注入）；报错解析与中文翻译：规则（按渲染序号）、分组（按名称，找不到再按序号）、分组循环引用、订阅、DNS、YAML 行号、分组 filter 非法正则导致的 panic、geo 下载失败、超时、找不到程序、无法识别的报错兜底。没做：apply 流程、M2 的保存时检查。
- 实测（mihomo v1.19.34 darwin/arm64）：T5 完成，结论写入设计文档第 17 节；发现 `-t` 的盲区——分组 filter 非法正则直接 panic、手动规则集非法条目只报 warning、classical + mrs 能通过、订阅拉取分组不存在能通过——已在开发文档 M2 任务里补上对应的保存时检查；`proxy group[i]` 的序号不是配置里的位置，改为按名称定位。循环引用报错里的分组顺序不固定（CI 上首次运行暴露），测试改为接受循环中任一分组。
- 测试：`kernel/mihomo` 覆盖率 98.1%（每类报错用真实样本）；集成测试用真实二进制验证合法配置通过、规则值 / 规则正则 / 分组循环 / 分组无成员 / 分组 filter panic 都定位到正确条目。全量 `go test -race ./...`、`go test -tags integration ./...` 通过。无用户可见变化，未新增端到端用例。
- 提交：`27f3eb4`、`4629244`

### 2026-12-02 · M1-I5 mihomo 渲染

- 范围：`internal/mask`（地址只留域名和最后 4 位，secret 全打码）；`internal/kernel` 共用类型；`internal/kernel/mihomo.Render`：基础设置（`exclude-uid` 自动加入管理服务 uid，`external-controller` / `secret` 由参数传入）、启用的订阅（`proxy-providers`）、分组、规则集（远程 + 手动，单个 IP 补前缀）、启用的规则（备注写成行尾注释）；用 yaml.v3 Node 生成后再解析取行号，得到订阅 / 分组 / 规则集 / 规则的行号映射。没做：原始覆盖合并（M2）、客户端模式（M7）、不兼容检测。
- 范围调整：计划写的是“基础设置 + 规则”，因规则引用分组名，不渲染分组无法通过 `mihomo -t`，订阅 / 分组 / 规则集的渲染一并完成（编辑页面和预检仍在 M2）。
- 测试：`kernel/mihomo` 覆盖率 98.2%、`mask` 100%；golden 3 份（完整、打码、最小）；行号映射逐条核对；打码不含订阅地址和 secret；停用条目不输出；`123` / `true` 等名称正确加引号。集成测试：未打码 golden 用真实 mihomo v1.19.34（darwin/arm64）`-t` 通过，CI 用 linux/amd64 再跑。全量 `go test -race ./...` 通过。无用户可见变化，未新增端到端用例。
- 提交：`a171894`

### 2026-12-02 · M1-I4 check

- 范围：`model.ValidationError`；`internal/check` 的 `Check` / `Introduced`，规则检查：类型合法、目标分组存在、规则集存在、值非空、`MATCH` 在最后、最后一条是 `MATCH`；只查启用的规则，序号按页面位置。没做：分组 / 订阅 / 规则集 / 原始覆盖 / DNS 检查（M2）、正则合法性。
- 与 demo 的差异：是否新引入按“条目 ID + 错误类型 + 引用值”判断，而不是按文案；插入规则导致序号变化时不会误判；目标从一个不存在的分组改成另一个不存在的分组算新错误。
- 测试：`check` 覆盖率 100%（每条检查、停用规则、按 order 排序、已有错误不阻塞无关修改、修好已有错误、引用失效）；全量 `go test -race ./...` 通过。无用户可见变化，未新增端到端用例。
- 提交：`61aa7a2`

### 2026-12-02 · M1-I3 store

- 范围：`internal/store`（`modernc.org/sqlite` v1.64.0，无 CGO）；嵌入式迁移 + `PRAGMA user_version`；表 `working`、`revisions`、`state`；`Working` / `SaveWorking`（带期望版本，0 表示首次写入，不一致返回 `ErrConflict`）/ `RecordApplied`（插入版本并更新状态，同一事务，哈希由快照计算）/ `Revision` / `State`；单连接 + WAL + busy_timeout；数据库文件以 600 创建，已存在的文件也收紧为 600。`go.mod` 升到 Go 1.26。没做：其余四张表、历史列表、`auto_apply` 修改。
- 测试：`store` 覆盖率 80.4%（版本冲突、20 个并发保存只有 1 个成功、重复打开不重复迁移且数据保留、回滚读写后哈希一致、db / -wal / -shm 权限 600、损坏数据报错）；全量 `go test -race ./...` 通过；`CGO_ENABLED=0` 交叉编译 linux/amd64、arm64、armv7 和 darwin 通过。无用户可见变化，未新增端到端用例。
- 提交：`0c5ba81`

### 2026-12-02 · M1-I2 model

- 范围：`internal/model` 的 `Snapshot` 及实体类型（JSON 字段与前端 `types.ts` 一致，用 `testdata/snapshot.json` 往返校验）；`Normalize`（订阅 / 规则集按 ID 排序，分组 / 规则按 order 排序并重排序号，nil 列表统一为空）；`Hash`（规范化 JSON 的 sha256，探测时间不参与）；`Diff`（条目增删改、规则与分组顺序变化各合并为一条、通用设置、原始覆盖、出口地区）；`RuleText`、`GroupName`、`InlineCount`。没做：`ValidationError` / `Revision` / `State`、内容合法性检查。
- 与 demo 的差异：分组顺序变化合并为一条“调整了分组顺序”，不再逐个报告“修改了 顺序”；哈希改为 sha256 并先规范化顺序号。
- 测试：`model` 单测全部通过，覆盖率 97.7%（改回原样、等价写法哈希不变，各类修改哈希变化，各实体增删改与排序差异，差异不泄露地址）；全量 `go test -race ./...`、Vitest 通过。无用户可见变化，未新增端到端用例。
- 提交：`f98ba2e`

### 2026-12-02 · M1-I1 仓库骨架 + 端到端框架

- 范围：`go.mod`；`cmd/junction` 的 `version` 子命令（版本经 `-ldflags` 注入）；`internal/config` 按开发文档 8.5 节解析环境变量（默认值按 native、格式校验、中文错误）；前端接入 Vitest（`utils.ts` 单测）；`fetch-kernels.sh` 支持 `darwin-amd64` / `darwin-arm64`；端到端框架：`test/e2e/harness`（假服务器 + 真实 mihomo）、Playwright 工程（桌面 + 手机宽度）、`make e2e`；CI 的 e2e 任务安装 Playwright 浏览器。没做：其他子命令、`junction` 接入 harness、假服务器的订阅 / 规则集接口、代理节点实例。
- 测试：Go 单测全部通过（`-race`），覆盖率 `config` 100%、`cmd/junction` 90.9%；Vitest 30 个通过；`make e2e` 本地（mihomo v1.19.34 darwin/arm64）与 CI（linux/amd64）通过：流量级冒烟（内核 API、经 mixed 端口访问假目标、REJECT 规则生效）+ 页面级冒烟 2 个 × 2 种宽度。`test/e2e/harness` 只由端到端用例覆盖。
- 问题：CI 首次运行时首个经代理请求返回 502——mihomo 的 API 就绪早于转发就绪；harness 就绪判断增加一次经 mixed 端口的探测，本地连续 30 次通过。
- 提交：`89df7f0`、`857be9f`

### 2026-12-02 · 测试改为以本地为主

- 开发过程中的验证都在本地完成（开发机 + 真实内核二进制；Linux 专属行为用本地 Linux 虚拟机或容器），小主机测试放在最后且不是必须的（决策 D31）。
- M0 不再包含小主机实测，标为已完成；T1–T8 分散到 M1-I6 / I7 / I8 / I13 和 M6；M1-I14 小主机复验改为可选；`AGENTS.md` 第 6.5 节同步修改。

### 2026-12-02 · 登录页副标题去掉“枢纽”

- 登录页副标题改为“代理管理服务 · 仅限局域网访问”，与网页标题一致。
- 测试：`npm run typecheck` 通过；浏览器截图确认。

### 2026-12-02 · 确定分支模型

- 开发分支 → `pre-release`（预发布，用户测试）→ 用户手动合入 `main`（决策 D30），写入 `AGENTS.md` 第 8 节。

### 2026-12-02 · 配置 GitHub Actions；内核改为在线更新

- 新增 CI（前端类型检查与构建、Go 单测、集成测试、端到端测试，未实现的部分自动跳过）和发版工作流（推送 `v*` 标签时打包 amd64 / arm64 / armv7 发行包并发布）。
- 新增 `deploy/kernels.lock`（默认内核版本 mihomo v1.19.34、sing-box 1.14.7 及 sha256）和 `scripts/fetch-kernels.sh`（下载并校验，已在 amd64、armv7 实测）。
- 修复：`package-lock.json` 记录的是内网 npm 源，GitHub 无法访问，改为官方源；actions 升级到最新大版本。CI 运行通过。
- 新需求 R11：内核在线更新，版本不写死（决策 D29），排入 M4。
- 提交：`33049a7`、`f6c3af8`

### 2026-12-02 · 确定最小迭代开发方式

- 开发按最小迭代进行：一次只做一个可独立验证的小功能，每个迭代完整测试并生成单元测试后再开始下一个（决策 D28）。
- M1 拆成 I1–I14 共 14 个迭代；前端补充 Vitest 单元测试。
- 端到端测试纳入每个迭代的完成标准：页面级、接口与流量级、系统级三层，框架在 M1-I1 搭建。

### 2026-12-02 · 开发顺序调整为先 native，并建立进度记录

- 决定先只做 native（systemd）部署，docker 放到最后的 M8（决策 D27）；M1 工期回到 2～3 周，集成测试改为直接运行内核二进制。
- 新增本文件，用于记录开发进度。

### 2026-12-02 · 支持 native 部署

- 新增需求 R10：docker 与 native 两种部署模式（决策 D26）；native 由 systemd 监管内核和管理服务，polkit 只授权管理服务控制内核服务，提供安装 / 卸载脚本。
- `exclude-uid` 改为渲染时自动注入管理服务自身 uid；demo 高级页同步为“额外排除 uid”。
- 新增实测项 T8（polkit 授权的 D-Bus 控制）。

### 2026-12-02 · 建立仓库并上传 GitHub

- 整理讨论结论，生成 `docs/design.md`、`docs/development.md`、`docs/decisions.md`、`AGENTS.md`。
- 目录改名为 `junction`，清理 demo 临时文件（Playwright 脚本、截图、配色与 Logo 对比页）；网页标题去掉“枢纽”。
- 初始化 git，创建私有仓库 https://github.com/jinglu99/junction 并推送。
- 提交：`9c4961d`

### 2026-12-02 · 界面 demo 完成（M0）

- 用 Vue 3 + Element Plus + 前端 mock 完成全部页面：规则、分组、订阅、规则集（远程 + 手动）、导出（含公网访问）、历史、高级（通用设置 + 双内核原始覆盖 + 预览），以及概览、代理、连接、运行规则、日志、设置。
- 覆盖的关键流程：草稿 → 应用失败定位 → 修正应用；订阅预检；出口地区探测；切换到 sing-box（不兼容拦截）；DNS 防泄漏与国内真实 IP；手动规则集；Clash 配置导出与公网访问。
- 品牌定为 Junction，Logo 为“节点网络”图形，主色信号橙 `#ea580c`。
- 过程中修复：应用成功后状态未刷新（数据库对象被重复加载）。
- 已知：vue-tsc 3 在当前组合下误报，固定使用 vue-tsc 2。

### 2026-12-02 · 需求讨论与设计评审

- 确定方案：不自研内核，只做管理层；草稿 + 显式应用 + 版本回滚；反代白名单；旁路由 + TUN 透明代理；兼容 sing-box 官方版；DNS 防泄漏；macOS 桌面客户端规划；配置导出与公网访问。
- 详见 `decisions.md` 的 D1–D25。
