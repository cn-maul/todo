# Todo 云服务

自托管的任务管理服务：**Go + SQLite + React 19 / HeroUI v3 + rosetta**。

- 网页端由本项目提供。
- 安卓等外部客户端通过版本化 **REST + SSE API** 接入（客户端另行开发）。
- AI 通过 [rosetta](https://github.com/cn-maul/rosetta) 接入，供应商与模型在网页设置页配置。

当前进度：**M4 Web 完善**。M1 交付任务 CRUD、编号、状态流转、子任务清单、
审计日志与增量同步 API；M2 增加加密的 LLM 配置、设置页/首次向导、协议探测、
模型列表、连接测试、用量汇总与 Token 轮换；M3 接入 rosetta Agent 循环、
14 个任务工具、SSE 流式对话、删除/带子任务完成的确认机制与 Web 聊天页；
M4 新增审计日志页（/logs）、回收站页（/trash）、导航扩展与响应式适配。

## 快速开始

要求：Go 1.27.4+、Node 24+。

```bash
# 有 make
make web-deps
make build

# 或者没有 make
./scripts/build.sh

./bin/todo serve
```

首次启动会生成 API Token 并打印一次，同时保存到 `data/token`。浏览器打开
`http://127.0.0.1:8787`，输入 Token 即可进入任务列表。

开发模式（两个终端）：

```bash
make run                 # Go 服务，127.0.0.1:8787
cd web && npm run dev    # Vite，5173，/api 代理到 Go
```

## 配置

全部通过环境变量，见 `.env.example`。常用项：

| 变量 | 默认 | 说明 |
|---|---|---|
| `TODO_LISTEN` | `127.0.0.1:8787` | 监听地址 |
| `TODO_DATA_DIR` | `./data` | 数据目录 |
| `TODO_TOKEN` | 自动生成 | API Token，至少 32 字节 |
| `TODO_MASTER_KEY` | 自动生成 | 加密 LLM Key 的主密钥（base64，32 字节） |
| `TODO_ALLOW_HTTP_LLM` | `false` | 允许 `http://` Endpoint（内网 Ollama） |
| `TODO_MAX_ITERATIONS` | `8` | 单轮对话最多工具循环次数（1–64） |
| `TODO_LOG_LEVEL` | `info` | `debug` / `info` / `warn` / `error` |

LLM 的 Endpoint / Key / 模型不写死在环境里：在网页「设置」或首次向导中配置，
加密存库并立即生效；`ROSETTA_*` 环境变量仅作引导，数据库配置优先。

## 数据与备份

```
data/todo.db       SQLite（WAL）
data/token         API Token
data/secret.key    LLM Key 加密主密钥（M2 起使用）
```

```bash
./bin/todo token            # 打印当前 Token
./bin/todo backup           # 备份到 data/backups/
./bin/todo backup /path/x.db
```

## API

- 契约：[docs/openapi.yaml](docs/openapi.yaml)
- 使用说明与示例：[docs/api.md](docs/api.md)

已实现：`/health`、`/status`、`/meta`；任务/子任务/审计日志全套 M1 端点；
M2 设置端点 `/settings/llm`（GET/PUT/DELETE）、`/settings/llm/probe`、
`/settings/llm/test`、`/settings/llm/usage`、`/setup/status`、`/token/rotate`；
M3 聊天端点 `/chat/sessions`、`/chat/sessions/{id}/messages`（SSE）、
`/chat/confirm`（SSE）、`/chat/sessions/{id}/cancel`；
M4 前端新增 `/logs` 审计日志页、`/trash` 回收站页。

聊天支持 14 个工具：查询/读取/新建/修改/完成/受阻/解除/取消/删除/恢复任务，
以及子任务增删改与勾选。删除与“带未完成子任务完成”会在对话里要求确认；
待确认操作 10 分钟有效。

## 目录

```
cmd/todo/            入口：serve / token / backup
internal/config/     环境变量
internal/store/      SQLite 与迁移
internal/task/       任务/子任务领域服务与审计
internal/chat/       会话、消息、Agent 循环、14 工具、确认流程
internal/settings/   LLM 配置、加密读写、探测/测试、用量
internal/secret/     主密钥与 AES-256-GCM
internal/httpapi/    路由、中间件、handler
internal/token/      API Token
web/                 React 源码 + go:embed
  pages/TasksPage.tsx       任务列表
  pages/TaskDetailPage.tsx  任务详情与子任务
  pages/ChatPage.tsx        对话（SSE、确认、工具状态）
  pages/SettingsPage.tsx    LLM 配置、用量、Token 轮换
  pages/LogsPage.tsx        审计日志（筛选、无限滚动）
  pages/TrashPage.tsx       回收站（恢复/永久删除）
  pages/ConnectPage.tsx     首次连接
docs/                OpenAPI 与 API 文档
deploy/              部署（M5）
```

## 安全

- 只通过 HTTPS 暴露（推荐 Cloudflare Tunnel）。
- 单用户 Bearer Token；Token 文件权限 `0600`，支持网页轮换。
- LLM API Key 使用 AES-256-GCM 加密（`data/secret.key`，`0600`），永不回传，
  日志不记录 Key。备份数据库时务必同时备份 `secret.key`。
- LLM Endpoint 默认只允许 HTTPS；拒绝元数据/链路本地/保留地址，并在实际连接
  时重新校验 DNS 解析结果。内网 HTTP 需显式设置 `TODO_ALLOW_HTTP_LLM=true`。
- 聊天只通过工具读写任务；删除与带子任务完成需界面确认，模型不能传 `force`。
  待确认操作 10 分钟过期，同一会话单飞，工具调用先落库再执行。
- 设置接口、聊天接口后续加限速（M5）；日志脱敏，不记录 Token、消息正文与 LLM Key。
- 不要提交 `.env`、`data/` 或任何密钥。

## 注意

`web/node_modules` 里存在第三方包的 Go 文件，因此 Go 命令不要用 `./...`；
Makefile 已枚举 `./cmd/... ./internal/... ./web`。
