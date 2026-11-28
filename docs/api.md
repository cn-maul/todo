# Todo API v1

供网页与外部客户端（安卓等）使用的 HTTP API。契约的机器可读版本见
[openapi.yaml](openapi.yaml)。

- Base URL：`https://<你的域名>/api/v1`
- 鉴权：`Authorization: Bearer <token>`
- 编码：JSON（请求与响应），UTF-8
- 时间：RFC3339 UTC，例如 `2026-11-26T09:00:00Z`
- 任务标识：`ref`（如 `T009`）、纯编号 `9`（优先按编号解析）或内部数字 `id`
- 错误体：`{"error":{"code":"...","message":"..."}}`
- 每个响应带 `X-Request-ID`，排障时请附带

## 1. 鉴权

除 `GET /health` 外，所有端点都需要 Token：

```bash
curl -s https://todo.example.com/api/v1/meta \
  -H "Authorization: Bearer $TODO_TOKEN"
```

- Token 首次启动自动生成，位于服务端 `data/token`，或用 `TODO_TOKEN` 指定。
- 错误或缺失 Token → `401 unauthorized`。客户端应清除本地 Token 并回到连接页。
- Token 轮换后旧 Token 立即失效。

## 2. 基础端点

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/health` | 免鉴权；`{status,version,api_version}` |
| GET | `/status` | 鉴权；DB、LLM 配置状态、任务数 |
| GET | `/meta` | 鉴权；API 版本、能力、限制 |

```bash
curl -s https://todo.example.com/api/v1/health
# {"api_version":1,"status":"ok","version":"0.4.0-m3"}

curl -s https://todo.example.com/api/v1/meta -H "Authorization: Bearer $TODO_TOKEN"
# {"api_version":1,"capabilities":["tasks","subtasks",...],"limits":{...},...}
```

`/meta` 的 `capabilities` 用于客户端特性开关，只列出当前已实现的能力：
`tasks`、`subtasks`、`audit_logs`、`incremental_sync`、`llm_settings`、`usage`、
`token_rotation`、`chat`、`sse`、`chat_confirm`。`limits` 用于表单校验（标题、
下一步、原因长度、子任务上限、日志条数、请求体上限、聊天消息长度、待确认操作
有效期）。`auth.managed_by_env` 为 `true` 时表示 Token 由 `TODO_TOKEN` 管理，
不能通过网页轮换。

## 3. 任务与子任务（M1，已实现）

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/tasks?status=&q=&updated_since=&include_deleted=` | 列表 |
| POST | `/tasks` | 新建 `{title,status?,next_step?}`，`status` 仅 `todo`/`active` |
| GET | `/tasks/{ref}` | 详情（含 `subtasks`；已删除任务也可读） |
| PATCH | `/tasks/{ref}` | 改 `title?/next_step?/status?/sort_order?` |
| POST | `/tasks/{ref}/complete` | 完成；有未完成子任务且无 `force` → `409 open_subtasks` |
| POST | `/tasks/{ref}/block` | 受阻 `{reason}` |
| POST | `/tasks/{ref}/unblock` | 解除受阻 |
| POST | `/tasks/{ref}/cancel` | 取消 `{reason}` |
| DELETE | `/tasks/{ref}` | 软删除 |
| DELETE | `/tasks/{ref}/purge` | 永久删除（仅限已软删除任务） |
| POST | `/tasks/{ref}/restore` | 恢复软删除 |
| POST | `/tasks/{ref}/reopen` | 重新打开已完成/已取消任务（回到 `todo`） |
| POST | `/tasks/{ref}/subtasks` | 新建子任务 `{title,sort_order?}` |
| PATCH | `/subtasks/{id}` | 改 `title?/done?/sort_order?` |
| DELETE | `/subtasks/{id}` | 删除子任务 |
| GET | `/logs?task=&limit=&before=` | 审计日志（倒序） |

状态：`active`（进行中）、`todo`（待办）、`done`（已完成）、`cancelled`（已取消）。

约束：

- `PATCH /tasks/{ref}` 的 `status` 只能在 `active` 与 `todo` 之间切换；
  `done` / `cancelled` 必须走 `complete` / `cancel`，以保留确认与原因。
- `PATCH /tasks/{ref}` 可带 `expected_updated_at`（加载时拿到的 `updated_at`）。
  若任务已被其他客户端修改，返回 `409 stale_update`，不会静默覆盖。
- `POST /tasks/{ref}/reopen` 把 `done` / `cancelled` 任务恢复到 `todo`，清空
  `completed_at` 与 `cancel_reason`，子任务勾选状态保留。对未结束或已删除的任务
  返回 `409 conflict`。
- `block`、`cancel` 的 `reason` 必填；完成时会自动清空受阻原因。
- 只有 `active` / `todo` 任务能增删改子任务或勾选；已完成/已取消任务只读，
  如有需要先 `reopen`。
- 子任务上限 50 条/任务，超限 → `409 subtask_limit`。
- `ref` 可用 `T009`、`9` 或内部数字 `id`；纯数字优先按编号（`seq`）解析。
- 删除是软删除，编号永不重用；`GET /tasks/{ref}` 仍返回该任务且
  `deleted_at` 非空，可用于恢复。
- `DELETE /tasks/{ref}/purge` 只能用于已软删除的任务；它会删除任务与子任务，
  且不可恢复。历史审计记录保留，但不再关联到该任务，并新增一条 `purged` 记录。
  对未删除任务调用返回 `409 conflict`。
- `POST /tasks` 不是幂等接口：移动端网络超时后，先 `GET /tasks?q=标题关键词`
  查重，再决定是否重试，避免重复建任务。

```bash
# 新建
curl -s -X POST https://todo.example.com/api/v1/tasks \
  -H "Authorization: Bearer $TODO_TOKEN" -H "Content-Type: application/json" \
  -d '{"title":"整理会考资料","status":"todo"}'

# 完成；若仍有子任务未完成
curl -s -X POST https://todo.example.com/api/v1/tasks/T001/complete \
  -H "Authorization: Bearer $TODO_TOKEN" -H "Content-Type: application/json" \
  -d '{"force":false}'
# 409 {"error":{"code":"open_subtasks","message":"..."}}
# 用户确认后带 {"force":true} 重试
```

写操作返回完整最新任务对象，可直接替换本地缓存。

请求体按严格模式解码：未知字段、JSON 之后的尾随内容返回 `400 invalid_request`；
超过 1 MiB 的请求体返回 `413 payload_too_large`。

### 增量同步

- 全量：`GET /tasks?include_deleted=true`
- 增量：`GET /tasks?updated_since=2026-11-26T09:00:00Z&include_deleted=true`
- 已删除任务以 `deleted_at` 非空返回（墓碑），客户端据此删除本地条目。
- `updated_since` 是**闭区间**（`>=`）。把响应的 `server_time` 作为下一次游标，
  并按 `id` 去重边界项，可避免同一秒内多条写入被漏掉。
- 子任务增删改也会推进父任务的 `updated_at`。增量同步拿到变化的 `ref` 后，
  再 `GET /tasks/{ref}` 取最新子任务清单。

### 审计日志分页

`GET /logs` 返回 `{items, count, has_more}`。`count` 是**本页条数**，不是总数；
`has_more` 表示还有更早的记录。取本页最后一条的 `id` 作为下一页的 `before`
（`id < before`），即可逐页加载。`task` 参数只接受任务编号（`T001`）、`seq`
或内部数字 id，不接受标题关键词。

## 4. 聊天（M3，已实现）

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/chat/sessions?limit=50` | 会话列表（按最近活动倒序） |
| POST | `/chat/sessions` | 新建会话；body 可省略，`{"title":"..."}` 可选 |
| GET | `/chat/sessions/{id}/messages` | 历史消息（按 id 正序） |
| GET | `/chat/sessions/{id}/pending` | 当前待确认操作 `{action: PendingAction \| null}` |
| POST | `/chat/sessions/{id}/messages` | 发消息 `{content,request_id?}`，返回 SSE |
| POST | `/chat/confirm` | 确认/拒绝危险操作 `{action_id,approve}`，返回新的 SSE |
| POST | `/chat/sessions/{id}/cancel` | 中止当前生成，返回 204 |

聊天需要已配置 LLM。消息正文最多 8000 字符；同一会话同时只能有一个生成
（否则 `409 chat_busy`）。发送接口按 Token 限速（`TODO_RATE_LIMIT_CHAT`，
默认 `10/min`），超限返回 `429 rate_limited` 与 `Retry-After`。

`request_id` 是客户端生成的幂等键（建议 UUID，最多 128 字符）：网络超时后用
同一个 `request_id` 重试，服务端不会重复写入用户消息或重复执行工具，而是返回
`409 duplicate_request`；此时直接刷新历史即可。`GET .../pending` 让刷新、切会话
或换设备后仍能找回确认卡片。

历史消息包含 `user`、`assistant`、`tool` 三种角色；
展示型客户端应忽略 `tool` 消息与内容为空的 `assistant` 消息（它们承载工具调用）。

### SSE 事件

响应头：`Content-Type: text/event-stream; charset=utf-8`、
`Cache-Control: no-cache, no-transform`、`X-Accel-Buffering: no`；每 15 秒
注释行 `: ping`。按空行分隔事件，支持 `event:`、多行 `data:`、`id:`；忽略未知
事件与注释。

| event | data |
|---|---|
| `meta` | `{"session_id":1,"message_id":42}`（连接建立后先发） |
| `text` | `{"delta":"..."}` |
| `thinking` | `{"delta":"..."}`（可忽略或折叠展示） |
| `tool` | `{"name":"create_task","state":"running","args":{...}}`；state 为 `running`/`done`/`error`/`rejected`/`skipped`，完成时带 `summary` |
| `task` | `{"action":"created","task":{...含 subtasks...}}`；子任务变更也推整份任务 |
| `confirm` | `{"action_id":"...","summary":"...","tool":"delete_task","args":{...}}` |
| `usage` | `{"prompt_tokens":123,"completion_tokens":45}`（每次模型调用后） |
| `done` | `{"stop_reason":"end_turn"}` |
| `error` | `{"code":"...","message":"..."}`（流保持打开，随后通常有 `done`） |

`done.stop_reason`：`end_turn`、`max_tokens`、`max_iterations`、
`awaiting_confirmation`、`cancelled`、`error`。

### 确认流程

1. `delete_task`、`cancel_task`，以及存在未完成子任务时的 `complete_task`，
   服务端**不执行**，而是发送 `confirm`，随后以
   `done {"stop_reason":"awaiting_confirmation"}` 结束。
2. 用户确认/拒绝 → `POST /chat/confirm {"action_id":"...","approve":true}`。
3. 该请求返回**新的 SSE 流**：执行（或记录“用户已取消”）、推送 `task`/`tool`，
   继续 Agent 循环并输出后续文本。
4. 待确认操作 10 分钟后过期；再次使用返回 `409 action_used` 或
   `409 action_expired`。有待确认操作时发新消息 → `409 awaiting_confirmation`，
   响应体带 `action`，客户端可据此重新展示确认卡片。

V1 不支持断点续传；断线后重试作为新消息发送。中止生成本身不会回滚已执行的写操作。

```bash
# 新建会话
curl -s -X POST https://todo.example.com/api/v1/chat/sessions \
  -H "Authorization: Bearer $TODO_TOKEN" -H "Content-Type: application/json" -d '{}'

# 发消息（SSE）
curl -N -X POST https://todo.example.com/api/v1/chat/sessions/1/messages \
  -H "Authorization: Bearer $TODO_TOKEN" -H "Content-Type: application/json" \
  -d '{"content":"把 T001 标记完成"}'

# 确认待确认操作
curl -N -X POST https://todo.example.com/api/v1/chat/confirm \
  -H "Authorization: Bearer $TODO_TOKEN" -H "Content-Type: application/json" \
  -d '{"action_id":"...","approve":true}'

# 中止
curl -s -X POST https://todo.example.com/api/v1/chat/sessions/1/cancel \
  -H "Authorization: Bearer $TODO_TOKEN"
```

## 5. 设置（M2，已实现）

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/settings/llm` | 当前配置（Key 打码） |
| PUT | `/settings/llm` | 保存；`api_key` 为空表示不改 |
| DELETE | `/settings/llm` | 清除数据库配置，回落环境变量 |
| POST | `/settings/llm/probe` | 探测协议并拉取模型列表 |
| POST | `/settings/llm/test` | 发起最小请求验证 |
| GET | `/settings/llm/usage?days=30` | 用量汇总（days 1–365） |
| GET | `/setup/status` | 首次配置状态 |
| POST | `/token/rotate` | 轮换 Token |

配置优先级：**数据库 > `ROSETTA_*` 环境变量 > 未配置**。网页保存后立即生效；
清除数据库配置会回落到环境变量。LLM 未配置不影响任务功能。

安全约束：

- API Key 使用 AES-256-GCM 加密存库。主密钥来自 `TODO_MASTER_KEY`（base64，
  32 字节）或 `data/secret.key`（首次自动生成，权限 `0600`）。
- **备份数据库时必须同时备份 `data/secret.key`**，否则已保存的 Key 无法解密。
- Key 永不回传，只返回 `api_key_set` 与末 4 位 `api_key_hint`；服务端日志不记录 Key。
- `endpoint` 仅允许 `https`；内网 Ollama 等 `http` 端点需设置
  `TODO_ALLOW_HTTP_LLM=true`。拒绝 URL 中的用户名/密码、query、fragment，
  以及云元数据、链路本地、组播和保留地址；私有网段与 loopback 允许。
  重定向与实际连接都会重新校验解析后的 IP，防止 DNS rebinding。
- `probe` 可在 `protocol` 为空时自动探测；`/models` 不可用时返回空模型列表与
  `warning`，仍可手填模型后 `test`。为避免代理绕过地址校验，LLM 请求不使用
  `HTTP(S)_PROXY`；需要代理时请改用可达的兼容网关 Endpoint。
- 重定向会重新校验目标；禁止 `https → http` 降级，跨源跳转会移除
  `Authorization` / `X-Api-Key` 等凭据头，请直接填写最终 Endpoint。
- `test` 会真正发送一条最小对话请求。上游业务错误用 `200 + ok=false + error`
  返回，便于网页直接展示；参数错误仍为 `400`。
- `POST /token/rotate` 仅在 `TODO_TOKEN` 未设置时可用，成功后旧 Token 立即失效，
  新 Token 只在这一次响应中出现。`TODO_TOKEN` 管理时返回
  `409 token_managed_by_env`。
- 用量来自实际对话调用（M3 起写入 `llm_usage`）；探测与测试不写入用量。
- `api_key` 留空表示沿用已保存的 Key，但**仅限 Endpoint 的 origin（协议/主机/端口）
  未变化**。更换 origin 时必须显式提供新 Key；`save`、`probe`、`test` 均执行该
  规则，避免把已保存的 Key 发往新的地址。

```bash
# 当前配置
curl -s https://todo.example.com/api/v1/settings/llm \
  -H "Authorization: Bearer $TODO_TOKEN"

# 保存（api_key 留空表示沿用已保存的 Key）
curl -s -X PUT https://todo.example.com/api/v1/settings/llm \
  -H "Authorization: Bearer $TODO_TOKEN" -H "Content-Type: application/json" \
  -d '{"provider":"deepseek","endpoint":"https://api.deepseek.com/v1",
       "model":"deepseek-chat","protocol":"openai-chat","api_key":"sk-..."}'

# 探测协议 + 模型列表
curl -s -X POST https://todo.example.com/api/v1/settings/llm/probe \
  -H "Authorization: Bearer $TODO_TOKEN" -H "Content-Type: application/json" \
  -d '{"endpoint":"https://api.deepseek.com/v1","api_key":"","protocol":""}'

# 测试
curl -s -X POST https://todo.example.com/api/v1/settings/llm/test \
  -H "Authorization: Bearer $TODO_TOKEN" -H "Content-Type: application/json" \
  -d '{"model":"deepseek-chat"}'
```

## 6. 错误码

| HTTP | code | 含义 |
|---|---|---|
| 400 | `invalid_request` | 参数错误 |
| 401 | `unauthorized` | Token 缺失或错误 |
| 404 | `not_found` | 资源不存在 |
| 409 | `conflict` | 状态冲突（如完成已取消任务、重开未结束任务） |
| 409 | `stale_update` | `expected_updated_at` 与当前版本不一致，需重新加载 |
| 409 | `duplicate_request` | `request_id` 已使用过，原请求已生效 |
| 409 | `open_subtasks` | 有未完成子任务，需 `force` |
| 409 | `subtask_limit` | 子任务达到 50 条上限 |
| 409 | `token_managed_by_env` | Token 由 `TODO_TOKEN` 管理，不能网页轮换 |
| 409 | `chat_busy` | 同一会话已有生成在运行 |
| 409 | `awaiting_confirmation` | 有待确认操作；响应体含 `action` |
| 409 | `action_used` / `action_expired` | 待确认操作已处理或已过期 |
| 413 | `payload_too_large` | 请求体超过 1 MiB |
| 429 | `rate_limited` | 聊天请求触发限速；看 `Retry-After` |
| 500 | `llm_key_unavailable` | 主密钥不匹配，需清除配置或重填 Key |
| 502 | `llm_upstream_error` | LLM 探测、测试或对话上游错误 |
| 504 | `llm_upstream_error` | 上游超时 |
| 503 | `llm_not_configured` | 尚未配置 AI |
| 503 | `llm_rate_limited` | 上游限流 |
| 500 | `internal` | 内部错误 |

重试建议：401 不重试；429/5xx 指数退避；409 `open_subtasks` 先问用户。

## 7. 兼容性

- `/api/v1` 内只做加法，不删字段、不改语义；客户端忽略未知字段与未知事件。
- 破坏性变更只在 `/api/v2`；旧版本至少保留一个发布周期。
- 请求头 `X-Client: android/<version>` 会写入服务端日志，便于排障。
