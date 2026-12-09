# AGENTS.md · Junction 设计与开发规范

Junction 是一个自建代理管理服务：以 docker 或 native（systemd）方式跑在家里的 Linux 小主机上作旁路由，用 mihomo（默认）或 sing-box 做透明代理，在网页上管理订阅、分组、规则，并能把配置导出给出门在外的设备。**我们不写代理内核，只写管理层。**

开始任何工作前，先读：

1. [`docs/README.md`](docs/README.md)：文档索引（每个目录放什么）
2. [`docs/progress/`](docs/progress/README.md)：开发进度（当前阶段、阻塞项、进度日志）
3. [`docs/design/`](docs/design/README.md)：设计（做什么、为什么这样做），按功能主题分文件，只读与任务相关的
4. [`docs/decisions/`](docs/decisions/README.md)：决策记录（哪些已定、哪些已取代、哪些未决）
5. [`docs/development/`](docs/development/README.md)：开发文档（结构、接口、表结构、构建、测试）
6. [`docs/milestones/`](docs/milestones/README.md)：里程碑与迭代任务清单

---

## 1. 工作方式

- **用中文沟通**，包括说明、提问、提交说明和界面文案；代码标识符用英文。
- **按最小迭代开发**（见第 6 节）：一次只做一个小功能，测完、记录、提交后再做下一个。
- **只做需求要求的改动**。顺手发现的问题、可选的优化单独列出来问，不要混进同一次改动。
- **已定的决策不重新讨论**。确实需要推翻时，先说明理由并征得同意，再新增一条决策并把旧条目标为“已取代”，不要改写旧条目（做法见第 7 节）。
- **未决事项不要自作主张实现**（见 [`docs/decisions/open.md`](docs/decisions/open.md) 和 [`docs/design/measurements.md`](docs/design/measurements.md)），需要时先问。
- 需求有多种合理做法时，给出推荐方案和主要取舍，让用户选择；用户精简方案时按最简实现，不要再加回配置项。
- 改了设计就同步改 `docs/design/` 下对应的主题文件；完成了里程碑任务就在 `docs/milestones/` 里勾选，并在 `docs/progress/log.md` 追加进度日志。

---

## 2. 设计红线（不得违反）

1. **配置文件只有管理服务一个写入者**。不允许任何脚本、启动流程重新生成或改写内核配置。
2. **结构化数据是唯一来源**。内核配置只是渲染产物；页面上不能直接编辑整份配置，原始覆盖不能写由管理服务生成的部分。
3. **编辑只写草稿，应用才生效**。任何修改工作副本的操作都必须带版本号（`If-Match`），不允许绕过“渲染 → 校验 → 应用 → 记录版本”流程直接改内核。
4. **校验失败不能影响运行中的配置**，草稿必须保留，错误要定位到具体条目。
5. **节点放 provider，只走热更新**。不把节点写进 `proxies:`，不走“改完重启内核”的路径（升级内核除外）。
6. **管理服务挂了不影响代理**。内核由 s6（docker）或 systemd（native）监管，不能是管理服务的子进程（服务器模式）；管理服务只通过 `KernelController` 控制内核，业务代码不得假设具体部署模式。
7. **引用一律存 ID**，渲染时换成名称（规则集按名称引用除外，改名时同步更新引用）。
8. **管理界面只在局域网**。公网只能访问独立订阅端口上的 `/sub/:token`；不得在订阅端口注册其他路由。
9. **`/kernel/*` 只按白名单放行**；`PUT /configs` 和 `/upgrade*` 永远拦截。内核升级只走 Junction 的在线更新流程：root 更新服务从官方仓库下载、校验 sha256、用新版本校验配置、失败自动回滚；**管理服务不得写入内核二进制目录**。
10. **订阅地址等同账号凭据**：日志、API 响应、历史、差异、预览一律打码；显示真实地址必须二次确认。
11. **管理服务自身的直连请求必须经 `DirectDialer`**（绕开 TUN），需要代理的请求显式走内核代理端口。
12. **数据模型和页面只面向内核适配器**，不在业务代码里写死某个内核的格式；当前内核不支持的功能置灰并说明原因。
13. **路径、监听地址、内核 API 地址全部可配置**；**禁止 CGO**（要能交叉编译 macOS 和 arm）。
14. **两种部署模式功能一致**（例外：docker 模式不支持 TUN 透明代理，决策 D43）：docker 和 native 共用同一套数据目录结构。**开发顺序先 native、docker 最后（M8）**：在此之前只验证 native，但不得写死 systemd，部署相关逻辑一律经 `KernelController` 和可配置路径。管理服务以非 root 用户运行，不得为了方便扩大其系统权限。

---

## 3. 代码规范

### 3.1 通用

- 只写必要的代码：不为假想需求加抽象、开关和兼容层；三段相似代码好过一个过早的抽象。
- 只在边界（用户输入、外部服务、内核输出）做校验和错误处理。
- 注释默认不写；只在“为什么”不明显时写一行（隐藏约束、绕过某个内核行为等），用中文。
- 不留调试代码、注释掉的代码和 TODO（未完成的事写进 `docs/milestones/` 对应的任务清单）。

### 3.2 Go（管理服务）

- 目录结构遵循 [`docs/development/README.md`](docs/development/README.md)「仓库结构」；包名短小、单数。
- `gofmt` / `go vet` 必须通过；错误用 `fmt.Errorf("...: %w", err)` 包装，面向用户的错误信息用中文。
- 所有网络和子进程调用带 `context` 和超时。
- 写文件一律“临时文件 + fsync + rename”。
- 涉及订阅地址、token、secret 的输出统一经打码函数，不要手写字符串截断。
- 复用 mihomo 的解析和 adapter 代码，不自己重写协议解析；依赖版本与镜像里的内核版本一致。

### 3.3 前端（Vue 3 + TypeScript）

- `<script setup lang="ts">`；严格类型，不用 `any`。
- **只通过 `src/api/` 访问后端**，页面不直接 `fetch`；接口函数签名即契约。
- 全局状态放 `src/stores/config.ts`；写操作统一经 `save()`（处理 409 / 422、自动应用）。
- 实体类型放 `src/types.ts`，与后端 `model.Snapshot` 保持一致。
- 模板里不要写带类型注解的箭头函数（vue-tsc 2 无法解析），挪到 `<script>` 里。
- 类型检查用 vue-tsc 2.x（3.x 在当前组合下误报）。

---

## 4. 界面与文案规范

- 组件库 Element Plus；**主色通过 `--el-color-primary*` 变量统一设置**（信号橙 `#ea580c`），组件里不要硬编码主色。状态色用 Element 自带的 success / warning / danger / info。
- 品牌：名称 Junction，Logo 用 `components/Logo.vue`（节点网络图形），不要另画。
- **文案**：中文、简短、说人话；说明“会发生什么 / 有什么影响”，例如“应用时会短暂断网”。不要只抛内核原始报错，要翻译并给出处理方法。
- **危险操作**（重启内核、切换内核、重置链接、删除）必须二次确认，并写清影响。
- **置灰必须有原因**：用 tooltip 或旁注说明（例如“当前内核 sing-box 不支持”）。
- 错误要定位：配置错误回填到具体行或卡片并标红，提供“去修改”跳转。
- 敏感信息默认打码。
- 每个页面都要适配深色主题和手机宽度（≤ 768px）。

---

## 5. 安全规范

- 管理密码 bcrypt；内核 secret 随机生成，不下发给浏览器。
- 数据库文件权限 600；不把 `data/`、数据库、导出文件、证书提交到仓库。
- 订阅端口：token ≥ 128 位、常量时间比较、错误统一 404、只信任配置的反向代理传来的 `X-Forwarded-For`、按 IP 限流与封禁。
- 新增任何对外可访问的入口，都要先更新 [`docs/design/security.md`](docs/design/security.md) 并征得同意。

---

## 6. 迭代与测试（必须遵守）

### 6.1 最小迭代

- **一次只做一个迭代**：每个迭代只交付一个能独立验证的小功能（纵向切片），规模控制在 1～3 天。不要一次性开发一大堆功能，不要同时开多个迭代。
- 迭代结束时程序必须可以构建、可以运行，之前迭代的功能不能被破坏。做不完的部分不合入，拆成下一个迭代。
- 迭代清单见 `docs/milestones/`（每个里程碑一个文件）；开始一个里程碑时先把它拆成迭代写进对应文件，再动手。

### 6.2 每个迭代的流程

1. **定范围**：在 [`docs/progress/README.md`](docs/progress/README.md) 的“当前”写明目标、范围、**不做什么**、验收标准。范围有疑问先问。
2. **写单元测试并实现**：测试与实现同步编写，先写能表达验收标准的测试。
3. **完整测试**：见 6.3，全部通过才算完成；失败就修，不跳过、不注释掉测试。
4. **更新文档**：勾选 `docs/milestones/Mx.md` 的任务，在 `docs/progress/log.md` 最上方追加日志（含测试结果和覆盖率），并更新 `docs/progress/README.md` 的“当前”。
5. **提交与合入**：在本迭代的开发分支上提交（说明写清迭代编号），推送并等 CI 通过后合入 `pre-release`（见第 8 节）；`main` 由用户手动合入。
6. 汇报本迭代做了什么、测了什么、没测什么，再开始下一个迭代。

### 6.3 完成标准（每个迭代都要满足）

- **单元测试**：新增和修改的代码都有单元测试；核心逻辑包（`model`、`check`、`inline`、`kernel/*` 渲染、`export`、`publicsrv`）行覆盖率 ≥ 80%。
- **全量回归**：`go test -race ./...` 全部通过（包括之前所有迭代的测试）；前端 `npm run typecheck` 和 `npm run test`（Vitest）全部通过。
- **端到端测试**：有用户可见变化（页面、接口行为、代理行为）的迭代，必须新增或更新端到端用例；提交前跑**完整**的端到端测试（`make e2e`），不是只跑新增的。端到端测试分层和环境见 [`docs/development/testing.md`](docs/development/testing.md)「端到端测试」。
- **集成测试**：涉及内核交互的跑集成测试（真实内核二进制）。
- 静态检查：`gofmt`、`go vet` 无问题。

### 6.4 单元测试规范

- Go：表驱动测试；测试文件与被测代码同包（`xxx_test.go`）；测试数据放 `testdata/`，渲染结果用 golden 文件，`-update` 参数更新。
- 单元测试**不访问网络、不依赖真实内核和 systemd**：网络用 `httptest`，内核控制用假的 `KernelController`，拨号用假的 `DirectDialer`，时间可注入。
- 集成测试用 `//go:build integration` 隔离，`go test -tags integration ./...` 运行。
- 前端：纯逻辑（接口层的数据转换、状态管理、工具函数、手动规则集解析等）用 Vitest 写单元测试，文件放在被测文件旁边（`xxx.test.ts`）；页面交互用 Playwright 端到端测试。
- 端到端：用例按用户流程命名（如 `rules-apply-fail-locate.spec.ts`）；不依赖外网，订阅、规则集由本地假服务器提供；失败时保留截图和 trace；用例之间互不依赖，每个用例从干净的数据目录开始。
- 每个修复的 bug 都要补一个能复现它的测试。

### 6.5 其他验证要求

- **前端改动**：`cd web && npm run typecheck` 通过；启动 `npm run dev`，用 Playwright 打开相关页面截图检查，确认没有控制台错误；涉及流程的改动要跑一遍对应流程（例如新增规则 → 应用失败定位 → 修正应用）。不能在浏览器里验证时，明确说明。
- **后端改动**：`gofmt`、`go vet`、`go test ./...` 通过；渲染相关改动更新 golden 并用真实内核二进制校验。
- **涉及内核行为的结论**（热加载、TUN、DNS），以本地对指定内核版本的实测为准（结论注明内核版本和平台），不要凭记忆下结论；不确定的写成“需实测”。
- **测试以本地为主**：开发机 + 真实内核二进制；systemd、TUN、nftables 等 Linux 专属行为用本地 Linux 虚拟机或容器。目标小主机测试放在最后，且不是必须的（决策 D31）。
- 汇报时说明实际验证了什么、没验证什么。

---

## 7. 文档规范

### 7.1 放在哪里

文档按主题分目录，每个目录有 `README.md` 作入口，总索引是 [`docs/README.md`](docs/README.md)。

| 目录 | 放什么 | 不放什么 |
|---|---|---|
| `docs/design/` | 设计：做什么、为什么、行为规则；按功能主题一个文件（订阅、规则、DNS、导出……） | 进度、任务、实施步骤 |
| `docs/development/` | 开发：仓库结构、后端接口、表结构、API 约定、前端、构建部署、测试策略 | 需求和取舍理由（放设计或决策） |
| `docs/milestones/` | 里程碑总览（`README.md`），每个里程碑一个文件（`M1.md`…）列迭代和任务复选框；里程碑之外的单项功能放 `standalone.md`，内核实测任务放 `experiments.md` | 实测结论（放 `design/measurements.md`） |
| `docs/decisions/` | 决策记录：`README.md` 是索引；按状态分 `accepted.md`（已定）、`superseded.md`（已取代）、`open.md`（暂缓与未决） | — |
| `docs/progress/` | `README.md`：当前阶段、阻塞项、各部分状态；`log.md`：进度日志 | 任务清单（只在里程碑里勾选） |
| `docs/specs/` | 专题设计：一个大功能的完整方案，文件名 `YYYY-MM-DD-主题-design.md` | — |
| `docs/plans/` | 实施计划：某个迭代的分步计划，文件名 `YYYY-MM-DD-迭代-主题.md`（如 `2026-12-08-m5-i1-darwin-tun-measure.md`） | — |
| `docs/images/` | 文档和 README 用的截图、示意图，文件名说明内容 | — |

- **一个文件一个主题**。新功能的设计写进对应的 `design/` 主题文件；没有合适的主题就新建文件。一个文件超过约 400 行，或混进了互不相关的主题，就按主题拆开（进度日志 `progress/log.md` 除外，它只按时间追加）。
- 一个功能的设计在主题文件里写不下（要几页方案、多个备选）时，完整方案放 `specs/`，在主题文件里写要点并链接过去。
- 文件名用英文小写加连字符；新增、改名、删除文件时同步更新所在目录的 `README.md` 和 `docs/README.md`。
- **同一件事只写一处**，其它地方链接过去。例如里程碑状态只在 `milestones/README.md`，内核行为结论只在 `design/measurements.md`，接口清单只在 `design/api.md`。

### 7.2 怎么写

- 中文，短句，说人话；先写结论，再写理由。代码标识符、命令、路径用反引号。
- 每个文件一个一级标题；标题不加章节编号。
- **引用用相对链接，不用章节号**：写 `[订阅预检](subscriptions.md)`，需要指到小节时在文字里写明小节名。不要写“第 7.2 节”这类会随拆分失效的编号。
- 代码注释和脚本里引用文档写仓库路径加小节名：`docs/design/rules.md「规则集」`。
- 引用决策写编号（`D43`），引用迭代写编号（`M5-I1`）。
- 设计文档写“是什么”，不写“谁在做、做到哪”；状态只写在 `progress/` 和里程碑复选框里。
- 内核行为结论注明内核版本、平台和日期；没实测的写“需实测”。
- 文档里不出现真实订阅地址、token、secret、公网 IP；示例用假数据，截图用测试环境。

### 7.3 何时更新

| 位置 | 何时更新 | 规则 |
|---|---|---|
| `docs/design/` | 设计变化 | 改对应主题文件；验收清单（`acceptance.md`）与需求同步 |
| `docs/decisions/` | 做出、推翻或搁置决定 | 新决策追加到 `accepted.md`（未决的追加到 `open.md`）末尾，编号取索引里最大编号 +1，同时在 `README.md` 索引加一行。**只追加不改写**：被整体推翻时新增一条决策，把旧条目原样移到 `superseded.md`，标题加“（已被 Dxx 取代）”；部分推翻时旧条目留在原处，只在标题注明。未决事项有了结论，移到 `accepted.md` 并改索引 |
| `docs/development/` | 结构、接口、表、构建、测试方式变化 | 改对应文件 |
| `docs/milestones/` | 开始或完成迭代 | 开始里程碑时先把迭代写进 `Mx.md`；完成任务勾选复选框；里程碑状态变化时改 `README.md` 总览；新里程碑新建文件 |
| `docs/progress/` | 每完成一段工作 | 在 `log.md` 最上方追加一条（日期、做了什么、结论、提交号）；同步更新 `README.md` 的“当前” |
| `AGENTS.md` | 规范变化 | 改动需征得同意 |

---

## 8. Git 与分支

### 8.1 分支模型

| 分支 | 用途 | 谁来合入 |
|---|---|---|
| `main` | 稳定分支；合入推送后 CI 自动打 `v*` 标签、发正式包，并把 `pre-release` 更新到这里 | **只由用户手动**从 `pre-release` 合入 |
| `pre-release` | 预发布分支；用户在这里测试，推送后 CI 自动发测试包（`v<版本>-rc.N`） | 开发分支测试完成后合入 |
| 开发分支 | 每次开发（一个迭代、一个修复、一次文档改动）一个分支 | — |

开发分支命名：`<类型>/<迭代或主题>`，类型同提交类型，例如 `feat/M1-I3-store`、`fix/apply-timeout`、`docs/dev-process`。

### 8.2 流程

1. 从最新的 `pre-release` 新建开发分支：`git switch pre-release && git pull && git switch -c feat/M1-I3-store`。
2. 在开发分支上开发和测试，满足第 6 节的完成标准。
3. 提交并推送开发分支，等待 CI 通过。
4. 合入 `pre-release`：`git switch pre-release && git pull && git merge --no-ff feat/M1-I3-store`；有冲突时解决后**重新跑完整测试**再提交。
5. 推送 `pre-release`，等 CI 通过后向用户汇报：合入了什么、测了什么、用户需要测什么，以及自动发布的测试包版本号（如 `v0.2.0-rc.3`）。
6. 等待用户测试。用户测试通过后**由用户手动合入 `main`**；不通过则新建修复分支，按同样流程合入 `pre-release`。合入 `main` 并推送后，CI 自动发正式包并把 `pre-release` 更新到 `main`，之后的开发分支从这个新 `pre-release` 拉。
7. 已合入的开发分支可以删除（本地和远程）。

### 8.3 禁止事项

- **不得向 `main` 提交、合入或推送**，不得在 `main` 上打标签——这些都由用户手动完成（`main` 推送后由 CI 自动打发版标签）。
- 不得对 `main`、`pre-release` 强制推送或改写历史。
- 不得跳过开发分支直接在 `pre-release` 上开发。
- 一个开发分支只做一件事，不要把多个迭代混在一个分支里。

### 8.4 提交

- 提交说明用中文，格式 `类型: 说明`，类型取 `feat` / `fix` / `refactor` / `docs` / `test` / `chore` / `ci`，说明写“为什么”。
- 一次提交只做一件事；迭代的提交说明带上迭代编号，例如 `feat(M1-I3): 工作副本存储与乐观锁`。
- 不提交 `node_modules`、构建产物、`data/`、任何凭据；测试不通过不提交。

---

## 9. 速查

```bash
# demo
cd web && npm install && npm run dev     # http://127.0.0.1:5173，密码 admin
cd web && npm run typecheck
cd web && npm run test                                # Vitest 单元测试

# 后端（M1 起）
go test -race ./...                                   # 全部单元测试
go test -race -cover ./internal/...                   # 覆盖率
go test -tags integration ./...                       # 集成测试（真实内核二进制）
make e2e                                              # 端到端测试（页面 + 接口 / 流量）
CGO_ENABLED=0 go build ./cmd/junction
docker compose -f deploy/docker/docker-compose.yml up -d      # docker 模式
sudo deploy/native/install.sh --lan-ip 192.168.1.10           # native 模式
```

| 位置 | 内容 |
|---|---|
| `web/src/api/` | 接口层（当前 mock） |
| `web/src/mock/` | demo 专用 mock，正式版删除；`render.ts` / `inline.ts` 逻辑迁移到 Go |
| `web/src/views/` | 页面 |
| `docs/` | 文档，按主题分目录，入口 `docs/README.md` |
