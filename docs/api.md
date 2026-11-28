# API

版本化 REST API，前缀 `/api/v1`。除 `/health` 外均需要请求头：

```
Authorization: Bearer <token>
```

Token 来源：服务器 `data/token` 文件（`./bin/todo token` 查看）或 `TODO_TOKEN` 环境变量。

错误统一返回 `{"error": {"code": "...", "message": "..."}}`；
校验类错误为 400 `invalid`，资源不存在为 404 `not_found`，
LLM 未配置为 400 `llm_not_configured`，LLM 上游错误为 502 `llm_upstream`。

## 健康

```
GET /health
→ 200 {"status":"ok","version":"...","api_version":1}
```

## 任务

字段：`id`（整数）、`title`（1–200 字符）、`done`（布尔）、`created_at`、`updated_at`（RFC3339 UTC）。
任务最多两级：顶级任务可有子任务（`parent_id` 指向父任务），子任务下不能再建子任务。
父任务有未完成子任务时无法标记完成（409 `open_subtasks`）；删除父任务会级联删除其子任务。
列表返回树形结构（子任务嵌套在 `subtasks` 字段）。

```
GET    /api/v1/tasks?q=关键词      列表；未完成在前，其余按 updated_at 倒序
POST   /api/v1/tasks               {"title": "买牛奶"} 或 {"title": "刷墙", "parent_id": 1}  → 201
PATCH  /api/v1/tasks/{id}          {"title": "...", "done": true}  只传要改的字段 → 200
DELETE /api/v1/tasks/{id}          永久删除（级联删除子任务）              → 204
```

示例：

```bash
TOK=$(./bin/todo token)
curl -s -H "Authorization: Bearer $TOK" http://127.0.0.1:8787/api/v1/tasks
curl -s -X POST -H "Authorization: Bearer $TOK" -H "Content-Type: application/json" \
     -d '{"title":"买牛奶"}' http://127.0.0.1:8787/api/v1/tasks
curl -s -X PATCH -H "Authorization: Bearer $TOK" -H "Content-Type: application/json" \
     -d '{"done":true}' http://127.0.0.1:8787/api/v1/tasks/1
curl -s -X DELETE -H "Authorization: Bearer $TOK" http://127.0.0.1:8787/api/v1/tasks/1
```

## 聊天

AI 对话会通过工具直接操作任务（查询/新建/修改/删除）。发送消息为**同步**请求：
内部完成工具调用循环（最多 8 轮）后一次性返回回复，LLM 响应较慢时需耐心等待
（客户端超时建议 ≥120 秒）。

```
GET    /api/v1/chat/sessions                       会话列表（最多 100 条）
POST   /api/v1/chat/sessions                       新建会话 → 201
DELETE /api/v1/chat/sessions/{id}                  删除会话（连带消息）→ 204
GET    /api/v1/chat/sessions/{id}/messages         历史消息，正序
POST   /api/v1/chat/sessions/{id}/messages         {"content": "帮我建个买牛奶的任务"}
                                                   → 200 {"reply": "已创建任务 #1…"}
```

消息只存 `user` / `assistant` 的最终文本；工具调用过程不落库。
发送前需在网页「设置」页（或 `PUT /settings/llm`）配置好 LLM。

## LLM 设置

```
GET    /api/v1/settings/llm    → 200 {"endpoint":"...","model":"...","has_key":true}
PUT    /api/v1/settings/llm    {"endpoint":"https://api.example.com/v1","model":"...","api_key":"sk-...","protocol":"auto"}
                               api_key 留空表示沿用已保存的 Key → 200
                               protocol: "auto"（默认，探测 Endpoint 自动判定）或手动指定
                               openai-chat / openai-responses / anthropic。自动探测失败会
                               默认 openai-chat；若对话报 401/404，手动指定正确协议即可。
DELETE /api/v1/settings/llm    清除配置 → 204
```

API Key 永不通过 GET 返回。
