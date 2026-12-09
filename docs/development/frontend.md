# 前端

## 前端

### 结构（`web/src`）

| 目录 / 文件 | 说明 |
|---|---|
| `api/http.ts` | fetch 封装：错误转 `ApiError`、401 跳登录页、SSE 解析 |
| `api/server.ts` | 已接入管理服务的接口（登录、状态、工作副本、规则、丢弃、应用） |
| `api/index.ts` | 尚未接入的页面仍在用的演示实现；页面接入后把对应函数移到 `server.ts` |
| `api/runtime.ts` | 运行时接口（当前用定时器模拟 WebSocket） |
| `mock/` | demo 专用：`db.ts`（localStorage）、`seed.ts`（演示数据）、`render.ts`（双内核渲染、校验、差异）、`inline.ts`（手动规则集）、`match.ts`（命中模拟）。正式开发后删除，`render.ts` / `inline.ts` 的逻辑迁移到 Go |
| `stores/config.ts` | 全局状态：工作副本、版本、未应用修改、应用弹窗、错误高亮、当前内核、主题 |
| `components/` | 布局、状态栏、应用弹窗、差异列表、Logo、YAML 编辑器、流量图、目标选择 / 标签 |
| `views/` | 每个页面一个文件 |
| `types.ts` | 实体类型，与后端 `model.Snapshot` 保持一致 |
| `styles.css` | 全局样式与主色变量（`--el-color-primary*`） |

表格在手机宽度（≤ 768px）下的次要列用 `v-if="!isMobile"` 不渲染，不要只用样式隐藏：表格的列宽表不会跟着变，后面的列会整体错位。

对话框和抽屉的宽度全局限制在屏幕宽度以内（`styles.css`），新页面的对话框照常写固定宽度即可；手机上不要假设“值留空也能保存”这类行为，用例里填上必填项。

### demo 转正式

1. `api/index.ts`、`api/runtime.ts` 的函数改为调用真实接口，签名不变；运行时数据改为经 `/kernel/*` 的 WebSocket。
2. 删除 `mock/`，渲染预览改用 `GET /api/preview`，校验错误来自后端。
3. 规则命中测试、出口探测、公网可达检测改为真实接口。
4. 登录改为会话 Cookie；接口基础地址由运行环境注入（桌面端需要）。

### 本地运行

前端需要后端。最省事的方式是启动端到端环境（假服务器 + 真实 mihomo + 真实 junction，数据在临时目录）：

```bash
make build                                       # 构建前端并编译 .cache/junction
MIHOMO_BIN=$PWD/.cache/kernels/mihomo JUNCTION_BIN=$PWD/.cache/junction \
  E2E_PORT=8080 go run ./test/e2e/harness/cmd/e2e-env   # http://127.0.0.1:8080，密码 e2e-password
cd web && npm run dev                            # http://127.0.0.1:5173，/api 转发到 JUNCTION_API（默认 127.0.0.1:8080）
npm run typecheck
```

已接入的页面：规则、分组、订阅、规则集、历史、高级（M1–M2）；概览、连接、日志、代理、运行规则、设置（M3）；导出（M7-I1，公网访问设置在 M7-I3 启用）。全部配置与运行页面均已接入，`Pending.vue` 占位已移除。

## demo 中的简化（正式实现时不要照搬）

| demo 做法 | 正式实现 |
|---|---|
| 数据存 localStorage，多标签页模拟并发 | SQLite + `If-Match` |
| 规则命中、出口探测、公网检测、订阅拉取、节点延迟都是模拟数据 | 真实网络操作 |
| 渲染、校验在前端（`mock/render.ts`） | 后端适配器 + 内核二进制校验 |
| 导出 token 在浏览器生成、明文保存 | 服务端生成，只存哈希 + 加密明文 |
| 运行时数据用定时器 | `/kernel/*` WebSocket |
| sing-box 节点 outbound 省略了凭据字段 | 完整协议映射 |
