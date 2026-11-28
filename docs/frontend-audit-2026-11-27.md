# Todo 前端代码审计报告

- **项目**：`github.com/cn-maul/todo`（React 19 + HeroUI v3 + TanStack Query v5 + Vite 8）
- **审计范围**：`web/src/**`、`web/screenshots.test.ts`、`web/screenshots/*`、`web/package.json`、`web/vite.config.ts`、`web/tsconfig.json`、`web/eslint.config.js`、`web/index.html`、`web/embed.go`
- **不在范围**：Go 后端实现细节（另有《后端代码审计报告》）、部署拓扑、真实浏览器端到端操作（审计时本地服务未运行）、第三方依赖 CVE 扫描（当前 npm registry 不支持 audit）
- **基线**：分支 `main`，提交 `a765eaf`
- **审计日期**：2026-11-27
- **方法**：逐文件静态审阅 + 与后端 API 契约交叉验证 + `npm run build` / `npm run lint` + 截图哈希与内容检查 + Playwright 运行结果检查 + XSS sink/存储点 grep

风险等级：**高** = 可直接泄露可用凭据，或使核心数据操作失效/产生误导且难以从 UI 恢复；**中** = 核心功能不可用、会话或状态损坏、可造成数据覆盖或削弱安全机制；**低** = 健壮性、可访问性、性能、契约一致性与加固项。

---

## 1. 结论摘要

前端整体结构清晰：TypeScript 严格模式、集中式 `APIClient`、服务端错误统一处理、SSE 解析正确处理分块与 CRLF、无 `dangerouslySetInnerHTML`/`innerHTML`/`eval` 等 XSS sink，生产 CSP 为 `script-src 'self'`，Rest API 使用 Bearer Token 而非 Cookie，因此不存在传统 CSRF 面。

但本次审计发现 **1 个凭据泄露事件** 和 **多个核心页面/流程的功能性缺陷**：

| 编号 | 级别 | 问题 | 主要位置 |
|---|---|---|---|
| F-1 | 高 | 仓库中提交了当前可用的 API Token；同文件的截图测试已完全失效 | `web/screenshots.test.ts:6` |
| F-2 | 高 | 回收站只查询 `cancelled`，已删除的普通任务不可见；“恢复/永久删除”语义与文案不符 | `web/src/pages/TrashPage.tsx:19-26, 57-73` |
| F-3 | 中 | 审计日志“加载更多”永不显示；分页会覆盖而非追加；按标题筛选后端不支持且无防抖 | `web/src/pages/LogsPage.tsx:20-39, 123-132` |
| F-4 | 中 | 设置页允许更换 Endpoint 时复用已保存的 LLM Key，暴露后端 H-2；无 Key 也可点“测试” | `web/src/pages/SettingsPage.tsx:266-319` |
| F-5 | 中 | Token 轮换后，旧 `APIClient` 的迟到 401 会清掉新 Token；跨标签页同样 | `web/src/App.tsx:18-40`；`web/src/lib/api.ts:271-275` |
| F-6 | 中 | 任务编辑器只以 `task.id` 为 key，服务端规范化或其他客户端更新后仍显示旧值，保存会覆盖新值 | `web/src/pages/TaskDetailPage.tsx:223-229, 465-486` |
| F-7 | 中 | 待确认操作只存在内存，刷新或切换会话后确认卡片消失，只能靠再次发消息触发 409 恢复 | `web/src/pages/ChatPage.tsx:125-131, 368-375` |

F-1 不是普通代码质量问题，而是**已发生的凭据泄露**。请先完成 Token 轮换，再处理其余问题。

---

## 2. 需要优先修复的问题

### F-1 仓库提交了可用的 API Token，且截图测试已失效【高】

**位置**

- 硬编码 Token：`web/screenshots.test.ts:6`
- 该文件已被 Git 跟踪，并存在于提交 `a765eaf`
- 截图生成物：`web/screenshots/*.png`（同样被跟踪）
- 忽略规则：`.gitignore` 只忽略 `/data/` 与根目录 `/*.png`，不会忽略 `web/screenshots/*.png`

**现状**

`web/screenshots.test.ts` 第 6 行直接写死了一个 Token 字符串。审计时已将该值与本地运行时 Token 文件 `data/token` 做过比对：**两者完全一致（长度均为 43）**。为避免二次扩散，本报告不复述该值。

这意味着本应只存在于被忽略的 `data/` 目录中的运行时凭据，已经进入了 Git 跟踪文件。当前仓库未配置远端（`git remote -v` 为空），这降低了公开暴露的概率，但任何本地克隆、备份、CI 缓存/制品、代码审阅附件或后续 push 都会携带它。

**影响**

持有该 Token 等价于拥有本应用的完整单用户权限：

- 读取、创建、修改、删除、恢复全部任务与子任务；
- 读取全部对话、审计日志、用量与设置元数据；
- 调用 Token 轮换接口，使真正的所有者被锁在门外；
- 结合后端审计报告中的 **H-2**（更换 Endpoint 时复用已保存的 LLM Key），可把已保存的 LLM API Key 发送到攻击者控制的 HTTPS Endpoint，从而进一步泄露独立于本应用的 LLM 凭据。

**同一文件的测试已完全失效**

即使不考虑 Token，`screenshots.test.ts` 也无法真正完成截图：

| 测试中的写法 | 实际前端约定 | 结果 |
|---|---|---|
| `localStorage.setItem('todo_token', t)` | `web/src/lib/token.ts:1` 使用 `todo.token` | Token 从未写入，页面停留在连接页 |
| `fetch(`${baseUrl}/api/tasks`)` | `web/src/lib/api.ts:237` 使用 `/api/v1` | 请求 404 |
| `a[href^="/task/"]` | 路由为 `/tasks/:ref`（`web/src/App.tsx:51`） | 永远找不到任务链接 |
| `waitForSelector('text=连接成功')` | UI 无此文案 | 超时后由 `.catch(() => {})` 吞掉 |
| `expect` 被导入但未使用 | ESLint `no-unused-vars` | `npm run lint` 失败（见 F-9） |

测试没有任何断言，所有等待失败都被 `.catch(() => {})` 静默吞掉，因此 Playwright 的 `.last-run.json` 仍显示 `"status": "passed"`。实际结果：

- `web/screenshots/01,02,05,06,07,08.png` 的 MD5 **完全相同**；
- `09,10.png`（移动端）也完全相同；
- `03.png` 仅因一次失败的 POST 后刷新而略有差异；
- **不存在 `04-task-detail.png`**，因为任务链接从未出现；
- 抽查 `01-connect.png` 与 `03-tasks-with-data.png`，两者都是连接页（版本 `0.4.0-m3`）。

也就是说，这组“全页面截图”实际上几乎全部是同一张连接页截图，却被提交为 UI 验收材料。当前图片中未看到任务正文等敏感数据，但测试的设计目标是登录后截取任务、设置、日志、回收站页面；一旦修复登录逻辑，它会把真实数据写入仓库。

**修复建议**

1. **立即轮换 Token**（优先级最高）：
   - 网页端「设置 → API Token → 轮换 Token」；
   - 或服务端执行：
     ```bash
     curl -X POST \
       -H "Authorization: Bearer $(cat data/token)" \
       http://127.0.0.1:8787/api/v1/token/rotate
     ```
   - 若 Token 由 `TODO_TOKEN` 环境变量管理，网页轮换会被拒绝；需更换环境变量并重启服务。
   - 轮换会使安卓等外部客户端立即失效，需同步更新。
2. **从测试中移除真实 Token**：改用 `process.env.TODO_TEST_TOKEN`，并在测试专用实例中使用临时数据目录与临时生成的 Token；绝不连接真实 `data/`。
3. **清理 Git 历史**：删除硬编码值后，如果确认该提交从未推送且无其他克隆，可 `git commit --amend`；否则使用 `git filter-repo` / BFG 替换全部历史中的该字符串。清理历史不能替代轮换——已经复制出去的值仍然有效。
4. **修复或删除截图测试**：增加 `web/playwright.config.ts`、`web` 下的 `test` 脚本与 `webServer` 配置；使用真实断言（例如登录后出现任务列表标题）；不要提交生成的截图。
5. **在 CI 中增加 secret scanning**（gitleaks / trufflehog），防止再次提交 Token、Key 或 `.env`。
6. 不要把该 Token 粘贴到 Issue、聊天、审计报告或截图中；当前报告已刻意省略其值。

---

### F-2 回收站只显示“已取消”任务，恢复/永久删除均不符合语义【高】

**位置**

- 查询：`web/src/pages/TrashPage.tsx:19-26`
- 操作：`web/src/pages/TrashPage.tsx:57-73`、`:192-207`
- 文案：`web/src/pages/TrashPage.tsx:84-87`
- 后端语义：`internal/task/service.go:484-528`（软删除）、`:530-567`（恢复只清 `deleted_at`）、`internal/httpapi/tasks.go`（无硬删除路由）

**现状**

页面查询写的是：

```ts
client.listTasks({
  include_deleted: true,
  status: "cancelled",
})
```

后端 `List` 的过滤是“状态 = cancelled 且包含已删除”，不是“所有已删除任务”。因此：

| 数据状态 | 是否出现在回收站 | “恢复”行为 | “永久删除”行为 |
|---|---|---|---|
| `cancelled`，未删除 | 是（但并未删除） | `Restore` 只清 `deleted_at`，本身为空 → **无任何效果** | `Delete` 设置 `deleted_at`；因查询仍包含已删除的 cancelled，**条目仍留在列表里** |
| `cancelled`，已删除 | 是 | 清 `deleted_at`，但状态仍是 cancelled，**仍留在回收站** | 已是删除态，`DeleteWithReason` 直接返回 `nil` → **无任何效果** |
| `active` / `todo` / `done`，已删除 | **否** | 无法从 UI 操作 | 无法从 UI 操作 |
| `active` / `todo` / `done`，未删除 | 否（正确） | — | — |

具体后果：

1. **真正的“已删除任务”绝大多数不会出现**。用户从任务详情删除一个进行中/待办/已完成任务后，在回收站里找不到它，只能通过已知 `ref` 直接访问 `/tasks/:ref`（该页在 `TaskDetailPage.tsx:207-221` 仍提供“恢复任务”），但 UI 没有任何入口发现这个 `ref`。
2. **回收站里出现的都是“已取消但未删除”的任务**，页头却写“已删除与已取消的任务”；`TrashItem` 的 `statusLabel` 三元表达式的 `"已删除"` 分支（`TrashPage.tsx:151`）在当前查询下永远不可达。
3. **“恢复”对未删除的 cancelled 任务是纯 no-op**，因为没有 reopen 能力；恢复后也不会重新出现在常规任务列表（除非勾选“含已取消”）。
4. **“永久删除”不是永久删除**：后端只有软删除，没有硬删除端点。更糟的是，对未删除的 cancelled 任务点击后只是补上 `deleted_at`，而查询仍会把它列出来，按钮看起来“没反应”；对已删除任务则是 no-op。文案“此操作不可撤销”（`TrashPage.tsx:66-67, 86`）与事实相反：数据仍在库中。
5. 这会形成错误的数据保留预期：用户以为已永久清除敏感任务，实际数据库和备份中仍有完整记录。

**修复建议**

1. **先明确产品语义**，推荐二者选一：
   - **回收站 = 仅已软删除任务**：前端用 `include_deleted: true` 拉取全部，再在客户端过滤 `deleted_at != null`（或后端增加 `deleted=true` 过滤）。已取消任务仍在任务列表的“含已取消”视图中管理。
   - **回收站 = 已删除 + 已取消**：列表必须同时展示两类，并分别提供正确操作；这要求后端支持 reopen。
2. **恢复按钮只在 `task.deleted_at != null` 时显示**；对未删除的 cancelled 任务，改用“重新打开”（需要后端新增 reopen 状态流转），不能复用 `restoreTask`。
3. **实现真正的永久删除**：后端增加带审计、二次确认、可能带保留期/延迟清除的 hard delete / purge 端点；在端点完成前，把按钮改名为“删除（可恢复）”并移除“不可撤销”文案，避免误导。
4. 为四种状态组合补前端/后端回归测试；空列表与加载态也覆盖。
5. 顺带修正 `TrashPage` 的批量 pending 状态：当前一个 mutation 会让所有条目的按钮同时禁用，体验较差（低优先级）。

---

### F-3 审计日志分页与筛选均不可用【中】

**位置**

- 查询与计数：`web/src/pages/LogsPage.tsx:20-39`
- “加载更多”条件：`web/src/pages/LogsPage.tsx:123-132`
- 后端计数：`internal/httpapi/tasks.go:264`（`Count: len(out)`）
- 后端筛选：`internal/task/service.go:661-690`（只接受 `T001`、`seq`、内部数字 id）

**现状**

后端 `listLogs` 返回的 `count` 是**当前页条数**，不是总数：

```go
writeJSON(w, http.StatusOK, auditLogListJSON{Items: out, Count: len(out)})
```

前端却把它当总数：

```ts
const total = logsQuery.data?.count ?? 0;
...
{(logs.length < total && logs.length > 0) ? <Button onPress={loadMore}> ... }
```

由于 `total === logs.length` 恒成立，“加载更多”按钮**永远不会渲染**；页面永远只显示第一页。页头“支持按任务筛选与无限滚动”的描述也不成立：没有滚动监听，只有这个永不出现的按钮。

即使把 `count` 改成总数，分页仍然有问题：

- `queryKey` 包含 `before`，`loadMore` 把 `before` 设为当前页最后一条日志 id；
- `placeholderData: prev => prev` 只在新请求期间保留旧页；
- 新页返回后 `logs` **整体替换**为下一页，而不是追加；
- 没有 `useInfiniteQuery` 或本地累积，因此点击后第一页会消失。

筛选框同样与后端契约不符：

- 标签写“按任务筛选（编号/标题/ID）”，占位符写“例如：T001 或 标题关键词”；
- 后端只解析 `T` 前缀编号、数字 `seq` 或内部 id，**不接受标题**；输入标题会得到 404，页面显示错误横幅；
- 输入没有防抖，`onChange` 每敲一个字符就发起一次查询；输入 `T001` 的过程中会先请求 `T`、`T0`、`T00` 并产生多次 404，配合 React Query `retry: 1` 还会翻倍；
- 未对输入做 `trim`，带尾随空格也会失败。

**修复建议**

1. 后端为日志接口返回 `total` / `has_more` / `next_before`，而不是每页 `len(items)`；或者前端用 `items.length === limit` 作为“可能还有”的保守判断（但最后一页会多一次空请求）。
2. 使用 `useInfiniteQuery`（`getNextPageParam` 取最后一页最后一条 id）并 `flatMap` 累积；或本地维护 `pages` 状态。
3. 明确筛选契约：
   - 若只支持编号，把标签改为“按任务编号（T001 或数字）”，占位符去掉“标题关键词”；
   - 若要支持标题，后端增加 `q` 参数并在 SQL 中过滤，前端再做 300ms 防抖。
4. 如果要保留“无限滚动”，用 `IntersectionObserver` 触发 `fetchNextPage`；否则删除该文案。
5. 对空结果、错误、加载中分别展示，避免 404 横幅在输入过程中闪烁。

---

### F-4 设置页在更换 Endpoint 时可复用已保存的 LLM Key【中】

**位置**

- 表单状态与请求：`web/src/pages/SettingsPage.tsx:252-305`
- 可用性判断：`web/src/pages/SettingsPage.tsx:262-319`
- 后端行为：`internal/settings/settings.go:574-607`（见后端报告 H-2）

**现状**

`probe` / `test` / `save` 都会把 `apiKey.trim()` 原样提交。当用户已保存过 Key、把输入框留空时，提交的是空字符串，后端会回填**已保存的 Key**。这套逻辑没有绑定 Endpoint 的 origin：

- 用户在设置页把 Endpoint 从 `https://api.openai.com/v1` 改成任意 HTTPS 地址，API Key 留空；
- 点击“探测模型”或“测试连接”，后端会把已保存的 Key 作为 `Authorization: Bearer ...` 发往新 Endpoint；
- 该行为没有额外确认，`probe`/`test` 也不写审计（后端 H-2）。

前端还放大了这个问题：

- `canTest`（`:319`）只要求 `endpoint` 与 `model`，**不要求 Key**。在没有保存 Key 的情况下也可以点“测试”，结果必然是后端 4xx；有保存 Key 时则直接触发上述复用。
- 表单没有记录“打开页面时的 Endpoint origin”，因此无法提示“你更换了 Endpoint，请重新输入 Key”。
- `httpEndpoint` 只对 `http://` 给出提示，与 Key 复用无关。

**影响**

- 任何能操作设置页的人（或借 XSS/泄露 Token 的攻击者）可以把 LLM Key 导向自己控制的 HTTPS 服务；`GET /settings/llm` 只显示末 4 位，容易让人误以为 Key 不可导出。
- LLM Key 往往在其他系统复用，泄露影响超出本应用。
- 这是后端 H-2 的前端利用路径，必须在两端同时修复。

**修复建议**

1. 前端记录加载时的 `config.endpoint`；当当前 `endpoint` 的 origin（scheme + host + port）与之不同且 `apiKey` 为空时：
   - 禁用“保存/测试/探测”；
   - 显示明确警告：“更换 Endpoint 必须重新输入 API Key，不能复用已保存的 Key”。
2. `canTest` 增加 `(!needsKey || apiKey.trim() !== "")`，与 `canProbe` 保持一致。
3. 后端按 H-2 做强制校验（origin 变化时拒绝回填），前端提示只作为 UX 辅助，不能作为信任边界。
4. 为 `probe` / `test` 增加审计（endpoint、是否复用 Key、结果），Key 打码。
5. 更新 `docs/api.md` 中 `"api_key": ""` 的示例语义。

---

### F-5 Token 轮换后的 401 竞态会清除新 Token【中】

**位置**

- Token 状态与 client 创建：`web/src/App.tsx:18-40`
- 统一 401 处理：`web/src/lib/api.ts:239-285`、`:482-483`
- 轮换成功回调：`web/src/pages/SettingsPage.tsx:621-628`

**现状**

`APIClient` 在构造时捕获 Token，并在任意 401 时调用无参数的 `onUnauthorized`：

```ts
constructor(token: string, onUnauthorized?: () => void) { ... }
...
if (res.status === 401) this.onUnauthorized?.();
```

`App.handleLogout` 会无条件执行 `clearToken()`、`queryClient.clear()`、`setToken("")`。

轮换成功后，`TokenCard` 调用 `onTokenChanged(data.token)`，而 `handleTokenChanged` 只做 `saveToken(value)` 与 `setToken(value)`。此时：

1. 任何在轮换前发出的、仍挂在旧 `APIClient` 上的请求（查询、mutation、SSE）如果返回 401，会调用旧闭包里的 `handleLogout`；
2. `handleLogout` 会把**刚写入 localStorage 的新 Token** 删除，并清空缓存，用户被踢回连接页；
3. 轮换成功后旧 Token 立即失效，因此这个 401 在理论上是可触发的；
4. 其他标签页仍持有旧 Token；它们在 401 后执行 `clearToken()`，会删除共享 localStorage 中的新 Token，导致当前标签页刷新后也丢失登录态。UI 文案说“所有已连接的客户端会立即退出”，但当前正在操作的标签页不应该因此丢失新凭据。

`refetchOnWindowFocus: false` 降低了触发概率，但不能消除 in-flight 请求与跨标签页场景。

**修复建议**

1. 让 401 携带“本次请求使用的 Token”，App 只在它仍等于当前 Token 时执行登出：
   ```ts
   const client = useMemo(
     () => new APIClient(token, () => {
       if (token === currentTokenRef.current) handleLogout();
     }),
     [token],
   );
   ```
   或在 `APIClient` 内把 `this.token` 传给 `onUnauthorized`。
2. 轮换成功后先 `queryClient.cancelQueries()`，再替换 Token；必要时 `queryClient.clear()`，避免旧凭据下的数据继续被使用。
3. 监听 `storage` 事件同步其他标签页：新 Token 写入时更新内存 Token；被删除时退出。仅靠 localStorage 共享不足以同步 React 状态。
4. 明确轮换后的产品行为：当前页保留新 Token 并继续工作，其他客户端需要重新输入；不要让“退出其他客户端”误伤当前页。
5. 增加一个回归测试/手动用例：轮换后立即触发一次旧客户端请求，确认新 Token 不会被清除。

---

### F-6 任务编辑器状态陈旧，可能覆盖其他客户端的新值【中】

**位置**

- `TaskEditor` 挂载 key：`web/src/pages/TaskDetailPage.tsx:223-229`
- 本地状态：`web/src/pages/TaskDetailPage.tsx:465-486`

**现状**

```tsx
<TaskEditor key={task.id} task={task} ... />
```

`TaskEditor` 内部用 `useState(task.title)` / `useState(task.next_step)` 初始化，只在组件首次挂载时读取 props。`key` 只包含 `task.id`，因此当同一个任务被重新拉取并获得新标题/下一步时，组件不会重建，输入框仍显示旧值。

结合项目“网页端 + 安卓等外部客户端”的定位，这会带来真实的 lost update：

1. 用户在网页打开任务详情，编辑器显示标题 `A`；
2. 安卓客户端（或 AI 聊天）把标题改为 `B`，详情页查询刷新，`task.title` 变为 `B`；
3. 网页输入框仍显示 `A`，用户点击保存；`TaskEditor.submit` 比较的是本地 `A` 与当前 props `B`，判定有变更，提交 `title: A`；
4. 客户端新的 `B` 被覆盖，且没有冲突提示或版本前置条件。

此外，服务端会 trim 标题；保存 `"  foo  "` 后 props 变为 `"foo"`，输入框仍显示带空格的值，虽然保存按钮会因 trim 后相等而禁用，但界面与服务端不一致。

**修复建议**

1. 在 `task.updated_at` 变化时同步本地状态，但仅当用户没有未保存编辑（dirty）时同步；或用 `key={`${task.id}:${task.updated_at}`}` 强制重置，并接受“未保存编辑会丢失”的取舍。
2. 增加 dirty 跟踪：`dirty = title !== initialTitle || nextStep !== initialNextStep`；服务端更新到达时，若 dirty 则提示“任务已在别处更新，是否丢弃本地修改/覆盖”。
3. 后端 PATCH 接受 `updated_at` 或版本号作为前置条件，冲突返回 409；前端展示冲突而不是静默覆盖。
4. 对所有会改变任务字段的入口（网页、AI、安卓）统一该并发策略。
5. 保存成功后以服务端返回的任务为准刷新编辑器状态。

---

### F-7 待确认操作只存在内存，刷新/切换会话后无法直接处理【中】

**位置**

- 状态：`web/src/pages/ChatPage.tsx:125-131, 168-171`
- 切换会话清空：`web/src/pages/ChatPage.tsx:368-375`
- 409 恢复：`web/src/pages/ChatPage.tsx:304-308`

**现状**

`pending` / `pendingRef` 只保存在 React 内存中，没有持久化，也没有从服务端查询待确认操作的接口。后果：

- 刷新页面后确认卡片消失；用户不知道有一个 10 分钟有效的待确认操作；
- 切换到其他会话会调用 `setPendingAction(null)`，切回来也不会恢复；
- 唯一恢复方式是再次发送消息，后端返回 `409 awaiting_confirmation` 并携带 `action`，前端在 `send` 的 catch 中恢复卡片；
- 用户无法在 UI 上主动“拒绝/取消”一个待确认操作，只能等待 10 分钟过期，或发送消息触发 409 后拒绝；
- 如果用户关闭标签页，待确认操作仍在服务端存活，但 UI 没有任何提示。

好的一面是：丢失 UI 状态不会导致操作被自动执行，确认机制仍然安全；问题主要是可用性与状态一致性。

**修复建议**

1. 将 `{ sessionID, action }` 写入 `sessionStorage`（按会话 key），页面加载/切换会话时恢复；确认、拒绝、过期、取消后清除。
2. 后端增加 `GET /chat/sessions/{id}/pending`，或在会话/消息列表响应中返回 pending 摘要；前端据此恢复和展示剩余 TTL。
3. 增加“取消待确认操作”的显式端点或复用现有取消接口语义，让用户不必等 TTL。
4. 切换会话时按会话保存 pending，而不是无条件清空。
5. 为刷新后恢复、切换会话后恢复、过期后清理补测试。

---

## 3. 低风险与加固建议

| 编号 | 问题 | 位置 | 建议 |
|---|---|---|---|
| F-8 | Playwright 截图测试没有配置、没有 `test` 脚本、没有断言，等待失败被吞掉，实际“通过”但截图全是连接页；缺少 `04-task-detail.png` | `web/screenshots.test.ts`；`web/package.json`；`web/` 无 `playwright.config.ts` | 增加 `playwright.config.ts` + `webServer` + 测试专用 Token/数据目录；用真实断言替代 `waitForSelector(...).catch(()=>{})`；在 CI 中单独运行或明确不运行；不要提交截图 |
| F-9 | `npm run lint` 在 HEAD 失败，CI 的 web job 会红 | `web/screenshots.test.ts:1`（`expect` 未使用） | 删除未使用导入或让测试真正使用 `expect`；把 lint 作为提交前检查 |
| F-10 | “停止”只请求服务端取消，不 abort 本地流；服务端取消失败时流会继续；离开页面时才会 abort | `web/src/pages/ChatPage.tsx:359-366`；`:155-157` | 在 `stop()` 中同时 `abortRef.current?.abort()`，并保留服务端取消作为权威操作；处理 abort 后的 UI 状态 |
| F-11 | 普通 GET 请求没有超时、没有 `cache: "no-store"`；`fetchHealth` 不接收 signal，连接页的 AbortController 实际不会取消请求 | `web/src/lib/api.ts:248-285, 553-557`；`web/src/pages/ConnectPage.tsx:12-22` | 为请求加 `AbortSignal.timeout(...)`；API 请求统一 `cache: "no-store"`；`fetchHealth(signal)` 透传 signal |
| F-12 | 没有全局 ErrorBoundary；React Query 对所有查询 `retry: 1`，包括 401/404，导致重复请求和错误横幅闪烁 | `web/src/main.tsx` | 增加顶层错误边界；`retry` 只对网络错误/5xx 生效，4xx 不重试 |
| F-13 | 任务列表一次性拉取全部任务并在客户端过滤，无分页；`pageError` 未包含 `setupQuery.error`；“已完成”标签计数不包含已取消，但列表在勾选“含已取消”时会包含 | `web/src/pages/TasksPage.tsx:49-91` | 个人规模可接受；数据量增大后改用分页/游标；把 setup 错误纳入横幅；统一 tab 计数口径 |
| F-14 | 可访问性：聊天输入框没有 label/`aria-label`；回收站搜索框没有 label；tablist 没有方向键处理；自动滚动总是强制到底部，用户向上阅读历史时会被拉回 | `web/src/pages/ChatPage.tsx:389-393, 542-559`；`web/src/pages/TrashPage.tsx:102-108`；`web/src/pages/TasksPage.tsx:164` | 补 `aria-label`；实现 roving tabindex/方向键；仅当用户已在底部时自动滚动，或提供“回到底部”按钮 |
| F-15 | 首屏体积偏大：CSS 494.47 kB（gzip 46.23 kB），JS 453.33 kB（gzip 142.01 kB），单 chunk；主要来自 HeroUI/Tailwind | `npm run build` 输出 | 考虑路由级 `lazy`/动态 import、HeroUI 按需引入、拆分 vendor；对移动端弱网有意义，但不阻塞发布 |
| F-16 | API Token 存在 `localStorage`，任何同源 JS（含被供应链攻击的依赖）都可读取；无过期时间 | `web/src/lib/token.ts:1-12` | 当前 CSP `script-src 'self'` 且未发现 XSS sink，风险可接受；可评估 `sessionStorage` 或内存态 + 重新认证；至少不要引入第三方脚本 |
| F-17 | 依赖漏洞扫描未能执行：当前 registry 为 `https://registry.npmmirror.com`，其 audit API 返回 `NOT_IMPLEMENTED` | `npm config get registry`；`npm audit --omit=dev` | 在 CI 使用官方 registry 或独立 SCA（Dependabot/Renovate/OSV-Scanner）；本次结论不包含依赖 CVE |
| F-18 | 生成的截图被 Git 跟踪，且测试会直接覆盖 `web/screenshots/*.png`；未来修复登录后可能把真实任务/设置/日志数据提交进仓库 | `.gitignore` 仅忽略根目录 `/*.png`；`web/screenshots/` | 从版本控制移除生成物；用 CI artifact 或文档截图流水线，使用演示数据并做脱敏 |
| F-19 | 前端处理 `usage` SSE 事件并展示 token 用量，但后端从未发送该事件，用量面板永远为空 | `web/src/pages/ChatPage.tsx:243-251`；后端报告 M-3 | 后端补发 `usage`，或前端/文档移除该展示；保持契约一致 |
| F-20 | `patchRun` 在 `setRun` 的 updater 内部修改 `runRef.current`；StrictMode 会双调用 updater，ref 可能被重复写入 | `web/src/pages/ChatPage.tsx:159-166` | 在 updater 外计算/赋值，或使用 `useEffect` 同步 ref；避免在纯函数式 updater 中做副作用 |
| F-21 | 危险操作依赖 `window.confirm`，样式不可控且无法展示操作详情；服务端仍有校验，因此不是安全边界 | `TrashPage.tsx`、`TaskDetailPage.tsx`、`SettingsPage.tsx` 多处 | 可替换为带操作摘要的确认对话框；确保确认文案与实际语义一致（尤其 F-2） |

---

## 4. 做得好的地方（建议保持）

- **无 XSS sink**：`src` 中未发现 `dangerouslySetInnerHTML`、`innerHTML`、`eval`、`new Function`、`document.write`；任务标题、日志详情、消息内容均由 React 转义。
- **CSP 较强**：`script-src 'self'` 无 `unsafe-inline`/`unsafe-eval`，`frame-ancestors 'none'`、`object-src 'none'`、`base-uri 'self'`、`form-action 'self'`；只有 `style-src` 因组件库需要保留 `'unsafe-inline'`。
- **认证方式无 CSRF 面**：Bearer Token 放在 `Authorization` 头，不使用 Cookie；所有变更走显式 API 调用。
- **集中式 API 客户端**：统一拼接 `/api/v1`、设置 JSON 头、解析错误体、集中处理 401；`APIError` 保留 `code`/`action`/`open_subtasks`，便于页面做针对性处理。
- **SSE 解析健壮**：`streamSSE` 使用 `fetch` + `ReadableStream`，正确处理 CRLF、跨 chunk 边界、末尾残留 buffer、AbortSignal、401 与错误 JSON；比 `EventSource` 更适合带 Authorization 的 POST 流。
- **流式对话的取消与清理**：组件卸载时 abort 正在进行的流；会话单飞、确认中禁用输入、失败恢复 pending 等状态处理较完整。
- **密钥展示克制**：设置页只显示 Key 末 4 位；保存后清空输入；从不回传完整 Key；Token 轮换后只显示一次并提供复制。
- **TypeScript 严格**：`strict`、`noUnusedLocals`、`noUnusedParameters`、`noFallthroughCasesInSwitch` 等开启；`npm run build`（含 `tsc --noEmit`）通过。
- **错误与空状态**：`ErrorBanner` 使用 `role="alert"`；列表、加载、空结果均有基本反馈。
- **响应式与结构**：页面拆分清晰，`PageShell` 统一导航与登出；移动端截图虽然失效，但布局使用 Tailwind 响应式类，代码层面具备适配基础。
- **未发现明显注入/开放重定向**：没有外部 `href`/`window.open`；路由使用 `react-router`，任务 `ref` 经 `encodeURIComponent` 拼路径。

---

## 5. 验证记录

### 5.1 构建与静态检查

```text
$ cd web && npm run build
vite v8.3.8 building client environment for production...
✓ 1901 modules transformed.
dist/index.html                   0.46 kB │ gzip:   0.31 kB
dist/assets/index-EhwoT6y2.css  494.47 kB │ gzip:  46.23 kB
dist/assets/index-BKFIXKBg.js   453.33 kB │ gzip: 142.01 kB
✓ built in 441ms

$ npm run lint
/home/dogge/项目/todo/web/screenshots.test.ts
  1:16  error  'expect' is defined but never used  @typescript-eslint/no-unused-vars

✖ 1 problem (1 error, 0 warnings)
```

`npm run build` 通过（`tsc --noEmit && vite build`）；`npm run lint` 在 HEAD 失败，因此 CI 的 `web` job（`.github/workflows/ci.yml` 中 `npm run lint`）会红。

### 5.2 依赖漏洞扫描

```text
$ npm config get registry
https://registry.npmmirror.com

$ npm audit --omit=dev
npm warn audit 404 Not Found - POST https://registry.npmmirror.com/-/npm/v1/security/advisories/bulk
npm error audit endpoint returned an error
```

当前 registry 不实现 npm audit API，**本次未完成依赖 CVE 扫描**；建议在 CI 使用官方 registry 或独立 SCA 工具。

### 5.3 截图与测试状态

```text
$ md5sum web/screenshots/*.png
0f2c587f9f5a259983833636ed1c086f  01-connect.png
0f2c587f9f5a259983833636ed1c086f  02-tasks-list.png
865e7a2f95196c0f87881760955582f5  03-tasks-with-data.png
0f2c587f9f5a259983833636ed1c086f  05-chat.png
0f2c587f9f5a259983833636ed1c086f  06-settings.png
0f2c587f9f5a259983833636ed1c086f  07-logs.png
0f2c587f9f5a259983833636ed1c086f  08-trash.png
7d9af9a40dcf934384e4de07f50fb292  09-mobile-tasks.png
7d9af9a40dcf934384e4de07f50fb292  10-mobile-chat.png
```

- `01/02/05/06/07/08` 六张完全相同，`09/10` 两张移动端相同；
- 不存在 `04-task-detail.png`；
- `web/test-results/.last-run.json` 显示 `"status": "passed"`，但没有实际断言，说明测试在“什么都没做成”的情况下也会通过；
- 抽查 `01-connect.png` 与 `03-tasks-with-data.png`，内容均为连接页（版本 `0.4.0-m3`）。

### 5.4 仓库状态与凭据检查

- `git ls-files` 确认 `web/screenshots.test.ts` 与 `web/screenshots/*.png` 被跟踪；
- `web/screenshots.test.ts:6` 的硬编码值与本地 `data/token` 比对结果：完全一致（长度 43）；报告不复述其值；
- 该文件存在于提交 `a765eaf`；
- `git remote -v` 无输出（当前未配置远端）；
- `.gitignore` 忽略 `/data/`，但不会忽略 `web/screenshots.test.ts` 或 `web/screenshots/*.png`。

### 5.5 与后端契约的交叉验证

- `internal/httpapi/tasks.go:264`：`Count: len(out)`，确认日志 `count` 是每页条数而非总数；
- `internal/task/service.go:484-528`：`DeleteWithReason` 为软删除，已删除时直接返回 `nil`；
- `internal/task/service.go:530-567`：`Restore` 仅在 `DeletedAt != nil` 时清空标记；
- `internal/task/service.go:661-690`：任务筛选只接受 `T` 前缀、数字 `seq` 或内部 id，不支持标题；
- 路由表无硬删除端点（见后端报告及 `internal/httpapi/server.go`）。

### 5.6 未执行的验证

- 审计时本地服务未运行（`http://127.0.0.1:8787/api/v1/health` 连接失败），未进行真实浏览器登录、点击与 E2E 操作；
- 未运行 Playwright（避免覆盖仓库中已跟踪的截图，且测试本身缺配置/断言）；
- 未执行依赖 CVE 扫描（见 5.2）；
- 前端没有单元/组件测试脚本，`web/package.json` 中无 `test` 命令。

---

## 6. 建议修复顺序

1. **F-1（今天内）**：轮换 Token → 移除硬编码 → 清理 Git 历史 → 用环境变量/测试专用 Token 重写测试 → CI 加 secret scanning。
2. **F-2**：先修回收站查询与按钮语义；与后端一起决定“回收站只放软删除任务”还是“同时支持 reopen”，并实现真正的永久删除或改正文案。
3. **F-3**：日志分页改为 `useInfiniteQuery`/累积，后端返回 `total`/`has_more`；筛选契约与防抖。
4. **F-4**：Key 与 Endpoint origin 绑定（前后端同时修），修正 `canTest`，补审计。
5. **F-5**：401 带 Token 身份校验；轮换后取消旧查询；跨标签页同步。
6. **F-6 / F-7**：任务编辑器的脏状态与冲突处理；待确认操作的持久化/查询接口。
7. **F-8 / F-9**：修复截图测试与 lint，恢复 CI 绿灯；不要让生成物继续污染仓库。
8. 其余低风险项按发布节奏处理。

---

*本报告基于静态审阅、本地构建/lint 与仓库证据，未对真实 LLM 供应商、生产部署或浏览器交互进行动态测试。F-1 中的凭据值已刻意省略，请勿在后续沟通中扩散。*
