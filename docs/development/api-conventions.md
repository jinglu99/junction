# API 约定

- 所有接口 JSON；前缀 `/api`；登录后用 HttpOnly 会话 Cookie（`junction_session`，30 天，只存在内存里，管理服务重启后需重新登录）。
- 管理密码以 bcrypt 存在 `settings` 表（`admin_password_hash`），由服务器上的 `junction password` 设置（终端上输入两次，或从标准输入读一行，安装脚本用后者）；未设置时登录接口提示运行该命令。
- `junction init`（native 由 `junction-init.service` 执行）：建 `DATA_DIR/mihomo`、写 `kernel.active`（默认 mihomo）、生成内核 secret（`settings.kernel_secret`）、写初始工作副本（决策 D34），渲染并用 `mihomo -t` 校验后写配置、记为版本 #1；之后每次执行：配置文件丢失则按已应用版本重写，内容不一致只提示不覆盖（应用一次即可恢复）。可重复执行。
- 返回给页面的快照一律经打码（订阅地址）；工作副本尚未初始化时接口返回 503 `not_initialized`。
- 修改工作副本的接口必须带 `If-Match: <workingVersion>`，响应返回新的 `workingVersion`。
- 错误格式：

```json
{ "code": "conflict", "message": "配置已在其他页面被修改，请刷新后再保存", "errors": [ { "entity": "rule", "id": "rule_x", "line": 173, "message": "..." } ] }
```

| HTTP | code | 场景 |
|---|---|---|
| 401 | unauthorized | 未登录 |
| 403 | forbidden | `/kernel/*` 白名单外 |
| 404 | not_found | 资源不存在；订阅端口上的任何非法请求 |
| 409 | conflict | `If-Match` 版本不一致 |
| 422 | invalid | 结构检查失败、预检未通过、引用中不能删除 |
| 423 | locked | 正在应用中；正在更新内核 |
| 503 | not_initialized | 工作副本尚未初始化（未运行 `junction init`） |
| 429 | rate_limited | 订阅端口限流（封禁期间统一返回 404） |

- **应用进度**：`POST /api/apply` 返回 `text/event-stream`，逐步推送 `Event`，最后一条包含结果（版本号、错误或提示）。前端 `ApplyDialog` 按事件更新步骤。内核更新（`POST /api/kernel/update`、`/rollback`）同样是事件流，前端 `KernelUpdateDialog` 显示步骤和结果。
- 接口清单见[接口清单](../design/api.md)。前端 `web/src/api/index.ts` 的函数签名就是接口契约，正式实现时保持函数签名不变，只替换内部实现。
