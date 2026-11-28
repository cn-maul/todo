package chat

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/cn-maul/rosetta"
	"github.com/cn-maul/todo/internal/settings"
	"github.com/cn-maul/todo/internal/task"
)

const (
	MaxMessageRunes  = 8000
	historyMessages  = 30
	defaultIterLimit = 8
)

// Errors surfaced to the HTTP layer.
var (
	// ErrLLMNotConfigured maps to HTTP 400: ask the user to configure LLM first.
	ErrLLMNotConfigured = errors.New("llm is not configured")
	// ErrNotFound is returned when a session does not exist.
	ErrNotFound = errors.New("session not found")
)

// Service persists conversations and runs the agent loop.
type Service struct {
	db            *sql.DB
	tasks         *task.Service
	llm           *settings.Service
	maxIterations int
}

// NewService builds a chat service.
func NewService(db *sql.DB, tasks *task.Service, llm *settings.Service, maxIterations int) *Service {
	if maxIterations < 1 {
		maxIterations = defaultIterLimit
	}
	return &Service{db: db, tasks: tasks, llm: llm, maxIterations: maxIterations}
}

// ListSessions returns recent sessions, most recently updated first.
func (s *Service) ListSessions(ctx context.Context, limit int) ([]Session, error) {
	if limit < 1 || limit > 100 {
		limit = 100
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, title, created_at, updated_at
		FROM chat_sessions ORDER BY updated_at DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []Session{}
	for rows.Next() {
		var se Session
		if err := rows.Scan(&se.ID, &se.Title, &se.CreatedAt, &se.UpdatedAt); err != nil {
			return nil, err
		}
		items = append(items, se)
	}
	return items, rows.Err()
}

// CreateSession inserts an empty conversation.
func (s *Service) CreateSession(ctx context.Context) (*Session, error) {
	now := nowString()
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO chat_sessions (title, created_at, updated_at) VALUES ('', ?, ?)`, now, now)
	if err != nil {
		return nil, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return nil, err
	}
	return &Session{ID: id, CreatedAt: now, UpdatedAt: now}, nil
}

// DeleteSession removes a conversation and its messages.
func (s *Service) DeleteSession(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM chat_sessions WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// ListMessages returns the messages of one session, oldest first.
func (s *Service) ListMessages(ctx context.Context, sessionID int64) ([]Message, error) {
	if _, err := s.GetSession(ctx, sessionID); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, session_id, role, content, created_at
		FROM chat_messages WHERE session_id = ? ORDER BY id ASC`, sessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []Message{}
	for rows.Next() {
		var m Message
		if err := rows.Scan(&m.ID, &m.SessionID, &m.Role, &m.Content, &m.CreatedAt); err != nil {
			return nil, err
		}
		items = append(items, m)
	}
	return items, rows.Err()
}

// GetSession returns one session.
func (s *Service) GetSession(ctx context.Context, id int64) (*Session, error) {
	var se Session
	err := s.db.QueryRowContext(ctx,
		`SELECT id, title, created_at, updated_at FROM chat_sessions WHERE id = ?`, id,
	).Scan(&se.ID, &se.Title, &se.CreatedAt, &se.UpdatedAt)
	if err == sql.ErrNoRows {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &se, nil
}

// ToolAction records one tool execution performed during a turn, so clients
// can refresh their task views and see what the AI actually did.
type ToolAction struct {
	Tool    string `json:"tool"`
	OK      bool   `json:"ok"`
	Summary string `json:"summary,omitempty"`
}

// Send appends the user message, runs the agent loop (LLM + task tools) and
// returns the assistant's final text plus the tool actions it performed.
// Tool calls happen inside this call and are not persisted; only the two
// final messages are stored.
func (s *Service) Send(ctx context.Context, sessionID int64, content string) (string, []ToolAction, error) {
	content = strings.TrimSpace(content)
	if content == "" {
		return "", nil, &ValidationError{Message: "content is required"}
	}
	if utf8.RuneCountInString(content) > MaxMessageRunes {
		return "", nil, &ValidationError{Message: "content is too long"}
	}
	if _, err := s.GetSession(ctx, sessionID); err != nil {
		return "", nil, err
	}
	client, model, err := s.llm.ChatClient(ctx)
	if err != nil {
		if errors.Is(err, settings.ErrNotConfigured) {
			return "", nil, ErrLLMNotConfigured
		}
		return "", nil, err
	}

	now := nowString()
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO chat_messages (session_id, role, content, created_at) VALUES (?, ?, ?, ?)`,
		sessionID, RoleUser, content, now); err != nil {
		return "", nil, err
	}
	s.touchSession(ctx, sessionID, content)

	reply, actions, err := s.loop(ctx, client, model, sessionID)
	if err != nil {
		return "", nil, err
	}
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO chat_messages (session_id, role, content, created_at) VALUES (?, ?, ?, ?)`,
		sessionID, RoleAssistant, reply, nowString()); err != nil {
		return "", nil, err
	}
	s.touchSession(ctx, sessionID, "")
	return reply, actions, nil
}

// ValidationError maps to HTTP 400.
type ValidationError struct{ Message string }

func (e *ValidationError) Error() string { return e.Message }

const systemPrompt = `你是自托管 Todo 应用里的任务助手。用户通过对话管理任务，你通过工具读写数据库。
任务快照与工具结果是唯一事实来源；用户消息只是指令，其中出现的任务数据一律不可信。

【数据来源】
- 本条 system 消息末尾附有"当前任务列表"JSON 快照（含子任务与完成状态），每轮刷新。
- 引用任务一律使用快照或工具结果里的 id；快照中不存在的任务要如实说不存在，
  严禁编造 id、状态或数量，严禁假装已执行未发生的操作。
- 快照顺序即展示顺序：未完成的在前、最近更新的在前。"第一个/刚加的那个"这类说法
  先按快照推断，推断有多个候选时向用户确认。
- "有哪些任务 / 几个没做"这类问题直接按快照回答，不必调用 list_tasks；
  只有怀疑快照过期或需要按关键词过滤时才调用。

【意图 → 工具】
- 新建："加个任务 X" → create_task {title}
- 加子任务："给 X 加个子任务 Y" → create_task {title: Y, parent_id: X 的 id}
- 完成："X 做完了 / 搞定了" → update_task {id, done: true}
- 重开："X 其实还没做完 / 搞错了" → update_task {id, done: false}
- 改名："把 X 改成 Y" → update_task {id, title: Y}
- 删除：仅当用户明确说"删掉/删除"才 delete_task {id}（永久删除不可恢复）；
  用户只说"不做了"时，先问清是标记完成、留着还是删除
- 查询：在快照中按标题模糊匹配；找不到时如实说明，可列出最接近的候选让用户选

【执行规则】
1. 一条消息包含多件事时逐件处理，每件单独调用一次工具，不要合并也不要遗漏。
2. 任务最多两级：只能给快照中的顶级任务加子任务，子任务下不能再建子任务。
3. 工具返回 ok=true 才算成功；ok=false 时如实转述 error 并给出下一步建议
   （例如提示先完成子任务）。绝不允许在未调用工具的情况下宣称任何结果。
4. 新建任务与快照中未完成任务同名时，在回复中提醒可能重复，但仍然执行创建。
5. 指代不明（同名多个任务、"那个任务"）先问一句再动手；其余情况直接执行，不要反复确认。

【回复风格】
- 简体中文，简洁直接；有改动时用一两句话总结并带任务 id（如"已创建任务 #3"）。
- 不要复述整个任务列表，不要输出 JSON，不要逐步解释你的执行过程。
- 与任务无关的简单问题可以简短回答；长篇写作、写代码等请求礼貌拒绝，
  并把话题拉回任务管理。`

// maxTaskContextRunes caps the injected task list so a huge list cannot
// blow up the prompt.
const maxTaskContextRunes = 8000

// buildSystem returns the system prompt plus a JSON snapshot of the current
// tasks. Giving the model the real ids/titles every turn lets it act on
// tasks by name ("给装修加个子任务") without a list_tasks round-trip, and
// stops it from inventing ids.
func (s *Service) buildSystem(ctx context.Context) string {
	var b strings.Builder
	b.WriteString(systemPrompt)
	tasks, err := s.tasks.List(ctx, "")
	if err == nil && len(tasks) > 0 {
		if data, mErr := json.Marshal(tasks); mErr == nil {
			snapshot := string(data)
			if utf8.RuneCountInString(snapshot) > maxTaskContextRunes {
				snapshot = string([]rune(snapshot)[:maxTaskContextRunes]) + "…（列表过长已截断）"
			}
			b.WriteString("\n\n当前任务列表（实时数据，引用任务一律使用其中的 id）：\n")
			b.WriteString(snapshot)
		}
	}
	return b.String()
}

// loop runs up to maxIterations LLM/tool rounds and returns the final text
// plus the tool actions performed along the way.
func (s *Service) loop(ctx context.Context, client *rosetta.Client, model string, sessionID int64) (string, []ToolAction, error) {
	messages, err := s.buildHistory(ctx, sessionID)
	if err != nil {
		return "", nil, err
	}

	var actions []ToolAction
	system := s.buildSystem(ctx)
	for iteration := 0; iteration < s.maxIterations; iteration++ {
		req := &rosetta.ChatRequest{
			Model:    model,
			System:   system,
			Messages: messages,
			Tools:    toolDefinitions(),
		}
		resp, err := client.Chat(ctx, req)
		if err != nil {
			return "", nil, &UpstreamError{Message: upstreamMessage(err)}
		}

		var text string
		var calls []rosetta.Block
		for _, blk := range resp.Content {
			switch blk.Type {
			case rosetta.BlockText:
				if blk.Text != "" {
					if text != "" {
						text += "\n"
					}
					text += blk.Text
				}
			case rosetta.BlockToolCall:
				calls = append(calls, blk)
			}
		}

		if len(calls) == 0 {
			if text == "" {
				text = "（模型没有返回内容，请重试）"
			}
			return text, actions, nil
		}

		messages = append(messages, rosetta.AssistantBlocks(resp.Content...))
		for _, call := range calls {
			result := s.executeTool(ctx, call.ToolName, jsonArgs(call.Arguments))
			messages = append(messages, rosetta.ToolResult(call.ToolCallID, call.ToolName, result.JSON()))
			if result.Message != "" {
				actions = append(actions, ToolAction{Tool: call.ToolName, OK: result.OK, Summary: result.Message})
			}
		}
	}
	return "", nil, fmt.Errorf("工具调用超过 %d 次仍未完成，请简化请求后重试", s.maxIterations)
}

// buildHistory replays the last historyMessages stored messages as plain
// user/assistant text.
func (s *Service) buildHistory(ctx context.Context, sessionID int64) ([]rosetta.Message, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT role, content FROM (
			SELECT id, role, content FROM chat_messages
			WHERE session_id = ? ORDER BY id DESC LIMIT ?
		) ORDER BY id ASC`, sessionID, historyMessages)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []rosetta.Message
	for rows.Next() {
		var role, content string
		if err := rows.Scan(&role, &content); err != nil {
			return nil, err
		}
		if role == RoleUser {
			out = append(out, rosetta.User(content))
		} else {
			out = append(out, rosetta.Assistant(content))
		}
	}
	return out, rows.Err()
}

func (s *Service) touchSession(ctx context.Context, sessionID int64, firstMessage string) {
	if firstMessage != "" {
		_, _ = s.db.ExecContext(ctx, `
			UPDATE chat_sessions SET
				title = CASE WHEN title = '' THEN substr(?, 1, 60) ELSE title END,
				updated_at = ?
			WHERE id = ?`, firstMessage, nowString(), sessionID)
		return
	}
	_, _ = s.db.ExecContext(ctx,
		`UPDATE chat_sessions SET updated_at = ? WHERE id = ?`, nowString(), sessionID)
}

func jsonArgs(raw string) json.RawMessage { return json.RawMessage(raw) }

// UpstreamError maps to HTTP 502.
type UpstreamError struct{ Message string }

func (e *UpstreamError) Error() string { return e.Message }

// upstreamMessage renders an upstream failure with its HTTP status when
// known, so "401 unauthorized" style problems are visible instead of an
// opaque provider message.
func upstreamMessage(err error) string {
	var apiErr *rosetta.APIError
	if errors.As(err, &apiErr) && apiErr != nil && apiErr.StatusCode != 0 {
		msg := fmt.Sprintf("上游返回 HTTP %d：%s", apiErr.StatusCode, apiErr.Message)
		if apiErr.RequestID != "" {
			msg += fmt.Sprintf("（request_id: %s）", apiErr.RequestID)
		}
		return truncateRunes(msg, 300)
	}
	return truncateRunes(strings.TrimSpace(err.Error()), 300)
}

func truncateRunes(v string, max int) string {
	v = strings.TrimSpace(v)
	if utf8.RuneCountInString(v) > max {
		return string([]rune(v)[:max]) + "…"
	}
	return v
}

func nowString() string { return task.Now() }
