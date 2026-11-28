# Todo

单用户的简单 Todo 应用：手动增删改查任务、和 AI 对话管理任务、对外暴露 REST API。
**Go + SQLite + React 19 / HeroUI + rosetta**，单二进制，网页由后端内嵌。

## 快速开始

要求：Go 1.27.4+、Node 24+。

```bash
# 一条命令：构建前端 + 后端并启动（Ctrl+C 停止）
./scripts/start.sh      # 或 make start

# 只构建、稍后手动启动
make build
./bin/todo serve
```

首次启动会生成 API Token 并保存到 `data/token`，用 `./bin/todo token` 查看。
浏览器打开 `http://127.0.0.1:8787`，输入 Token 即可使用。

开发模式（两个终端）：

```bash
make run                 # Go 服务，127.0.0.1:8787
cd web && npm run dev    # Vite，5173，/api 代理到 Go
```

## 功能

- **任务**：标题 + 完成/未完成；增、删、改、查，删除为永久删除。
- **AI 对话**：在「对话」页和 AI 聊天，AI 可通过 4 个工具（查询/新建/修改/删除任务）
  直接操作任务，也能回答任务相关的简单问题。需先在「设置」页配置 LLM
  （Endpoint / 模型 / API Key，保存时会探测一次 Endpoint）。
- **API**：见 [docs/api.md](docs/api.md)，供安卓等外部客户端使用，Bearer Token 鉴权。

## 配置

全部通过环境变量，见 `.env.example`：

| 变量 | 默认 | 说明 |
|---|---|---|
| `TODO_LISTEN` | `127.0.0.1:8787` | 监听地址 |
| `TODO_DATA_DIR` | `./data` | 数据目录 |
| `TODO_TOKEN` | 自动生成 | API Token，至少 32 字节 |
| `TODO_LOG_LEVEL` | `info` | `debug` / `info` / `warn` / `error` |

## 数据

```
data/todo.db   SQLite（WAL）：任务、聊天记录、LLM 配置
data/token     API Token
```

备份 = 复制 `todo.db`（可用 `VACUUM INTO` 或停服后直接拷贝）。

## 目录

```
cmd/todo/            入口：serve / token / version
internal/store/      SQLite 与迁移
internal/task/       任务 CRUD
internal/chat/       会话、消息、4 工具同步 agent 循环
internal/settings/   LLM 配置（明文存库，单机自托管）
internal/httpapi/    路由、中间件、handler
internal/token/      API Token
web/                 React 源码 + go:embed
docs/api.md          API 文档
```

## 安全

- 单用户 Bearer Token；文件权限 `0600`。
- LLM API Key 明文存于 SQLite（目录权限 0700）；介意者自行加密存储。
- 公网暴露建议 Cloudflare Tunnel / 反代 + HTTPS。
- `go test ./cmd/... ./internal/... ./web`（注意不要用 `./...`，
  `web/node_modules` 里有第三方 Go 文件）。
