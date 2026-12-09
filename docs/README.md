# Junction 文档

按主题分目录，每个目录有一个 `README.md` 作为入口。写文档前先读 [`AGENTS.md`](../AGENTS.md) 的“文档规范”一节。

| 目录 | 内容 | 什么时候看 |
|---|---|---|
| [`design/`](design/README.md) | 设计：做什么、为什么这样做；按功能主题一个文件 | 动手前了解某个功能的设计；改了设计就同步改这里 |
| [`development/`](development/README.md) | 开发：仓库结构、后端接口、表结构、API 约定、前端、构建部署、测试策略 | 写代码、加表、改构建或测试时 |
| [`milestones/`](milestones/README.md) | 里程碑：总览、每个里程碑一个文件的迭代与任务清单（复选框） | 开始或完成一个迭代时 |
| [`decisions/`](decisions/README.md) | 决策记录：索引，加按状态分的已定 / 已取代 / 暂缓与未决 | 想知道某件事为什么这样定、能不能改时 |
| [`progress/`](progress/README.md) | 开发进度：当前阶段与阻塞项，加进度日志 | 接手工作、汇报进度时 |
| [`specs/`](specs/) | 专题设计：一个较大功能的完整方案（文件名 `日期-主题-design.md`） | 功能复杂到设计文档一节写不下时 |
| [`plans/`](plans/) | 实施计划：某个迭代的分步执行计划（文件名 `日期-迭代-主题.md`） | 按计划执行某个迭代时 |
| [`images/`](images/) | README 和文档里用的截图 | — |

## 设计文档一览

| 文件 | 主题 |
|---|---|
| [design/README.md](design/README.md) | 概述、需求、总体架构、为什么能不重启 |
| [design/data-model.md](design/data-model.md) | 数据模型、编辑与应用流程 |
| [design/subscriptions.md](design/subscriptions.md) | 订阅、预检、出口地区探测、手动订阅 |
| [design/rules.md](design/rules.md) | 分组、规则、规则集 |
| [design/dns.md](design/dns.md) | DNS 设置与防泄漏 |
| [design/deployment.md](design/deployment.md) | 旁路由形态、docker / native 部署 |
| [design/kernels.md](design/kernels.md) | 内核适配器、原始覆盖、切换内核、在线更新 |
| [design/export.md](design/export.md) | 配置导出、公网访问、入站 |
| [design/runtime.md](design/runtime.md) | 运行时页面、`/kernel/*` 白名单、看门狗、备份、流量统计 |
| [design/web.md](design/web.md) | 网页布局与页面 |
| [design/security.md](design/security.md) | 安全汇总 |
| [design/desktop.md](design/desktop.md) | macOS 桌面客户端 |
| [design/measurements.md](design/measurements.md) | 待实测项与实测结论（内核行为以这里为准） |
| [design/acceptance.md](design/acceptance.md) | 验收测试清单 |
| [design/api.md](design/api.md) | 管理服务 API 与用到的内核 API |
