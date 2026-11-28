package chat

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/cn-maul/rosetta"

	"github.com/cn-maul/todo/internal/config"
	"github.com/cn-maul/todo/internal/settings"
	"github.com/cn-maul/todo/internal/task"
)

const (
	defaultSessionTitle = "新对话"
	maxContentRunes     = 8000
	sessionListLimit    = 100
	toolResultLimit     = 50
	pendingTTL          = 10 * time.Minute
	titleRunes          = 40
	maxRequestIDRunes   = 128
)

// Service owns chat persistence and in-flight generations.
type Service struct {
	db    *sql.DB
	tasks *task.Service
	llm   *settings.Service
	cfg   config.Config
	log   *slog.Logger

	mu     sync.Mutex
	active map[int64]*Turn
}

// NewService builds the chat service.
func NewService(db *sql.DB, tasks *task.Service, llm *settings.Service, cfg config.Config, log *slog.Logger) *Service {
	if log == nil {
		log = slog.Default()
	}
	return &Service{
		db:     db,
		tasks:  tasks,
		llm:    llm,
		cfg:    cfg,
		log:    log,
		active: make(map[int64]*Turn),
	}
}

// Emitter receives SSE events. Emit must be safe to call repeatedly and
// should return an error once the client is gone.
type Emitter interface {
	Emit(event string, data any) error
}

// Turn is one exclusive generation in a session.
type Turn struct {
	svc       *Service
	sessionID int64
	ctx       context.Context
	cancel    context.CancelFunc
	parent    context.Context
	client    *rosetta.Client
	config    *settings.Resolved

	userMessageID int64
	action        *PendingAction
	approve       bool
}

// ListSessions returns recent conversations, newest activity first.
func (s *Service) ListSessions(ctx context.Context, limit int) ([]Session, error) {
	if limit <= 0 || limit > sessionListLimit {
		limit = sessionListLimit
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, title, created_at, updated_at FROM chat_sessions
		 ORDER BY updated_at DESC, id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]Session, 0, 8)
	for rows.Next() {
		var item Session
		if err := rows.Scan(&item.ID, &item.Title, &item.CreatedAt, &item.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// CreateSession inserts a conversation.
func (s *Service) CreateSession(ctx context.Context, title string) (*Session, error) {
	title = strings.TrimSpace(title)
	if runeLen(title) > 80 {
		return nil, invalid("title", "must be at most 80 characters")
	}
	if title == "" {
		title = defaultSessionTitle
	}
	now := task.Now()
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO chat_sessions (title, created_at, updated_at) VALUES (?, ?, ?)`,
		title, now, now)
	if err != nil {
		return nil, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return nil, err
	}
	return &Session{ID: id, Title: title, CreatedAt: now, UpdatedAt: now}, nil
}

// GetSession loads one conversation.
func (s *Service) GetSession(ctx context.Context, id int64) (*Session, error) {
	var item Session
	err := s.db.QueryRowContext(ctx,
		`SELECT id, title, created_at, updated_at FROM chat_sessions WHERE id = ?`, id,
	).Scan(&item.ID, &item.Title, &item.CreatedAt, &item.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrSessionNotFound
	}
	if err != nil {
		return nil, err
	}
	return &item, nil
}

// ListMessages returns the full stored history for a session.
func (s *Service) ListMessages(ctx context.Context, sessionID int64) ([]Message, error) {
	if _, err := s.GetSession(ctx, sessionID); err != nil {
		return nil, err
	}
	return s.loadHistory(ctx, sessionID)
}

// BeginTurn validates a new user message and reserves the session. requestID
// is an optional client-generated idempotency key: reusing it in the same
// session returns ErrDuplicateRequest instead of writing the message twice.
func (s *Service) BeginTurn(ctx context.Context, sessionID int64, content, requestID string) (*Turn, error) {
	content = strings.TrimSpace(content)
	if content == "" {
		return nil, invalid("content", "is required")
	}
	if runeLen(content) > maxContentRunes {
		return nil, invalid("content", fmt.Sprintf("must be at most %d characters", maxContentRunes))
	}
	requestID = strings.TrimSpace(requestID)
	if runeLen(requestID) > maxRequestIDRunes {
		return nil, invalid("request_id", fmt.Sprintf("must be at most %d characters", maxRequestIDRunes))
	}
	for _, r := range requestID {
		if r < 0x20 || r == 0x7f {
			return nil, invalid("request_id", "must not contain control characters")
		}
	}
	if _, err := s.GetSession(ctx, sessionID); err != nil {
		return nil, err
	}
	if err := s.expireActions(ctx); err != nil {
		return nil, err
	}

	turn, err := s.reserve(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	ok := false
	defer func() {
		if !ok {
			turn.Close()
		}
	}()

	if action, err := s.pendingForSession(ctx, sessionID); err != nil {
		return nil, err
	} else if action != nil {
		return nil, &ErrAwaitingConfirmation{Action: *action}
	}

	client, resolved, err := s.llm.ChatClient(turn.ctx)
	if err != nil {
		return nil, err
	}
	turn.client = client
	turn.config = resolved

	msgID, err := s.insertUserTurn(turn.ctx, sessionID, content, requestID)
	if err != nil {
		return nil, err
	}
	turn.userMessageID = msgID
	ok = true
	return turn, nil
}

// insertUserTurn writes the user message and, when request_id is set, its
// idempotency record in one transaction. The unique index resolves concurrent
// retries: exactly one inserts, the other gets ErrDuplicateRequest.
func (s *Service) insertUserTurn(ctx context.Context, sessionID int64, content, requestID string) (int64, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()

	now := task.Now()
	res, err := tx.ExecContext(ctx,
		`INSERT INTO chat_messages
		     (session_id, role, content, tool_calls, content_blocks, tool_call_id, status, created_at)
		 VALUES (?, 'user', ?, '[]', '[]', '', 'done', ?)`,
		sessionID, content, now)
	if err != nil {
		return 0, err
	}
	msgID, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	if requestID != "" {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO chat_requests (session_id, request_id, message_id, created_at)
			 VALUES (?, ?, ?, ?)`,
			sessionID, requestID, msgID, now); err != nil {
			if strings.Contains(err.Error(), "UNIQUE constraint failed") {
				return 0, ErrDuplicateRequest
			}
			return 0, err
		}
	}

	title := truncateRunes(content, titleRunes)
	if title != content {
		title += "…"
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE chat_sessions
		 SET title = CASE WHEN title = '' OR title = ? THEN ? ELSE title END,
		     updated_at = ?
		 WHERE id = ?`,
		defaultSessionTitle, title, now, sessionID); err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return msgID, nil
}

// PendingForSession returns the pending confirmation for a session, expiring
// stale ones first. It lets a client that lost local state recover the card.
func (s *Service) PendingForSession(ctx context.Context, sessionID int64) (*PendingAction, error) {
	if _, err := s.GetSession(ctx, sessionID); err != nil {
		return nil, err
	}
	if err := s.expireActions(ctx); err != nil {
		return nil, err
	}
	return s.pendingForSession(ctx, sessionID)
}

// BeginConfirm reserves a session to resolve a pending action.
func (s *Service) BeginConfirm(ctx context.Context, actionID string, approve bool) (*Turn, error) {
	actionID = strings.TrimSpace(actionID)
	if actionID == "" {
		return nil, invalid("action_id", "is required")
	}
	action, err := s.loadAction(ctx, actionID)
	if err != nil {
		return nil, err
	}
	if action.Status != "pending" {
		return nil, ErrActionUsed
	}
	if expiredAt(action.ExpiresAt) {
		_ = s.expireAction(ctx, action)
		return nil, ErrActionExpired
	}

	turn, err := s.reserve(ctx, action.SessionID)
	if err != nil {
		return nil, err
	}
	ok := false
	defer func() {
		if !ok {
			turn.Close()
		}
	}()

	// Re-read under the session lock: another stream may have resolved it
	// between the first read and acquiring the lock.
	action, err = s.loadAction(ctx, actionID)
	if err != nil {
		return nil, err
	}
	if action.Status != "pending" {
		return nil, ErrActionUsed
	}
	if expiredAt(action.ExpiresAt) {
		_ = s.expireAction(ctx, action)
		return nil, ErrActionExpired
	}

	client, resolved, err := s.llm.ChatClient(turn.ctx)
	if err != nil {
		return nil, err
	}
	turn.client = client
	turn.config = resolved
	turn.action = action
	turn.approve = approve
	ok = true
	return turn, nil
}

// Cancel stops the generation currently running in the session. It reports
// whether there was one.
func (s *Service) Cancel(sessionID int64) bool {
	s.mu.Lock()
	turn, ok := s.active[sessionID]
	s.mu.Unlock()
	if !ok {
		return false
	}
	turn.cancel()
	return true
}

// SessionID reports which conversation this turn belongs to.
func (t *Turn) SessionID() int64 { return t.sessionID }

// Close releases the session lock.
func (t *Turn) Close() {
	t.svc.mu.Lock()
	if t.svc.active[t.sessionID] == t {
		delete(t.svc.active, t.sessionID)
	}
	t.svc.mu.Unlock()
	t.cancel()
}

func (s *Service) reserve(parent context.Context, sessionID int64) (*Turn, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, busy := s.active[sessionID]; busy {
		return nil, ErrBusy
	}
	ctx, cancel := context.WithCancel(parent)
	turn := &Turn{svc: s, sessionID: sessionID, ctx: ctx, cancel: cancel, parent: parent}
	s.active[sessionID] = turn
	return turn, nil
}

func (s *Service) touchSession(ctx context.Context, sessionID int64, firstMessage string) error {
	title := truncateRunes(firstMessage, titleRunes)
	if title != firstMessage {
		title += "…"
	}
	_, err := s.db.ExecContext(ctx,
		`UPDATE chat_sessions
		 SET title = CASE WHEN title = '' OR title = ? THEN ? ELSE title END,
		     updated_at = ?
		 WHERE id = ?`,
		defaultSessionTitle, title, task.Now(), sessionID)
	return err
}

func (s *Service) insertMessage(ctx context.Context, sessionID int64, role, content string, calls []StoredToolCall, toolCallID, status string) (int64, error) {
	return s.insertMessageBlocks(ctx, sessionID, role, content, calls, nil, toolCallID, status)
}

func (s *Service) insertMessageBlocks(ctx context.Context, sessionID int64, role, content string, calls []StoredToolCall, blocks []StoredBlock, toolCallID, status string) (int64, error) {
	if calls == nil {
		calls = []StoredToolCall{}
	}
	if blocks == nil {
		blocks = []StoredBlock{}
	}
	rawCalls, err := json.Marshal(calls)
	if err != nil {
		return 0, err
	}
	rawBlocks, err := json.Marshal(blocks)
	if err != nil {
		return 0, err
	}
	if status == "" {
		status = "done"
	}
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO chat_messages
		     (session_id, role, content, tool_calls, content_blocks, tool_call_id, status, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		sessionID, role, content, string(rawCalls), string(rawBlocks), toolCallID, status, task.Now())
	if err != nil {
		return 0, err
	}
	if _, err := s.db.ExecContext(ctx,
		`UPDATE chat_sessions SET updated_at = ? WHERE id = ?`, task.Now(), sessionID); err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (s *Service) loadHistory(ctx context.Context, sessionID int64) ([]Message, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, session_id, role, content, tool_calls, content_blocks, tool_call_id, status, created_at
		 FROM chat_messages WHERE session_id = ? ORDER BY id ASC`, sessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]Message, 0, 32)
	for rows.Next() {
		var m Message
		var rawCalls, rawBlocks string
		if err := rows.Scan(&m.ID, &m.SessionID, &m.Role, &m.Content, &rawCalls, &rawBlocks,
			&m.ToolCallID, &m.Status, &m.CreatedAt); err != nil {
			return nil, err
		}
		if rawCalls != "" && rawCalls != "[]" {
			if err := json.Unmarshal([]byte(rawCalls), &m.ToolCalls); err != nil {
				return nil, fmt.Errorf("decode tool calls for message %d: %w", m.ID, err)
			}
		}
		if rawBlocks != "" && rawBlocks != "[]" {
			if err := json.Unmarshal([]byte(rawBlocks), &m.Blocks); err != nil {
				return nil, fmt.Errorf("decode content blocks for message %d: %w", m.ID, err)
			}
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *Service) setMessageStatus(ctx context.Context, id int64, status string) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE chat_messages SET status = ? WHERE id = ?`, status, id)
	return err
}

// findToolResult implements tool-call idempotency: a repeated call id returns
// the persisted result instead of running the mutation twice.
func (s *Service) findToolResult(ctx context.Context, sessionID int64, callID string, afterID int64) (string, bool, error) {
	if callID == "" {
		return "", false, nil
	}
	var content string
	err := s.db.QueryRowContext(ctx,
		`SELECT content FROM chat_messages
		 WHERE session_id = ? AND role = 'tool' AND tool_call_id = ? AND id > ?
		 ORDER BY id ASC LIMIT 1`, sessionID, callID, afterID,
	).Scan(&content)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return content, true, nil
}

func (s *Service) saveUsage(ctx context.Context, sessionID, messageID int64, model, protocol string, usage rosetta.Usage) error {
	if usage.InputTokens == 0 && usage.OutputTokens == 0 && usage.TotalTokens == 0 {
		return nil
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO llm_usage
		     (session_id, message_id, model, protocol, prompt_tokens, completion_tokens, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?)`,
		sessionID, messageID, model, protocol, usage.InputTokens, usage.OutputTokens, task.Now())
	return err
}

func (s *Service) expireActions(ctx context.Context) error {
	type expired struct {
		id        string
		sessionID int64
		callID    string
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, session_id, tool_call_id FROM pending_actions
		 WHERE status = 'pending' AND expires_at <= ?`, task.Now())
	if err != nil {
		return err
	}
	var items []expired
	for rows.Next() {
		var item expired
		if err := rows.Scan(&item.id, &item.sessionID, &item.callID); err != nil {
			rows.Close()
			return err
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()

	for _, item := range items {
		res, err := s.db.ExecContext(ctx,
			`UPDATE pending_actions SET status = 'expired' WHERE id = ? AND status = 'pending'`, item.id)
		if err != nil {
			return err
		}
		n, _ := res.RowsAffected()
		if n == 0 {
			continue
		}
		if _, err := s.db.ExecContext(ctx,
			`UPDATE chat_messages SET status = 'done'
			 WHERE session_id = ? AND status = 'pending_confirm'`, item.sessionID); err != nil {
			return err
		}
		if err := s.ensureToolResult(ctx, item.sessionID, item.callID,
			`{"ok":false,"error":"expired","message":"确认已过期，操作未执行"}`); err != nil {
			return err
		}
	}
	return nil
}

// expireAction resolves one stale action. It is used by the confirm path,
// where a pending action may lapse between the initial read and execution.
func (s *Service) expireAction(ctx context.Context, action *PendingAction) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE pending_actions SET status = 'expired' WHERE id = ? AND status = 'pending'`, action.ID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return nil
	}
	if _, err := s.db.ExecContext(ctx,
		`UPDATE chat_messages SET status = 'done'
		 WHERE session_id = ? AND status = 'pending_confirm'`, action.SessionID); err != nil {
		return err
	}
	return s.ensureToolResult(ctx, action.SessionID, action.ToolCallID,
		`{"ok":false,"error":"expired","message":"确认已过期，操作未执行"}`)
}

// ensureToolResult guarantees that an assistant tool call has a matching
// result message, keeping the stored conversation valid for the next request.
func (s *Service) ensureToolResult(ctx context.Context, sessionID int64, callID, content string) error {
	if callID == "" {
		return nil
	}
	if _, found, err := s.findToolResult(ctx, sessionID, callID, 0); err != nil {
		return err
	} else if found {
		return nil
	}
	_, err := s.insertMessage(ctx, sessionID, "tool", content, nil, callID, "done")
	return err
}

func (s *Service) insertAction(ctx context.Context, action PendingAction) error {
	args := action.Args
	if len(args) == 0 {
		args = []byte("{}")
	}
	now := task.Now()
	expires := time.Now().UTC().Add(pendingTTL).Format(settings.TimestampLayout)
	action.CreatedAt = now
	action.ExpiresAt = expires
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO pending_actions
		     (id, session_id, tool_name, args, tool_call_id, summary, status, created_at, expires_at)
		 VALUES (?, ?, ?, ?, ?, ?, 'pending', ?, ?)`,
		action.ID, action.SessionID, action.Tool, string(args), action.ToolCallID,
		action.Summary, now, expires)
	return err
}

func (s *Service) loadAction(ctx context.Context, id string) (*PendingAction, error) {
	var action PendingAction
	var args string
	err := s.db.QueryRowContext(ctx,
		`SELECT id, session_id, tool_name, args, tool_call_id, summary, status, created_at, expires_at
		 FROM pending_actions WHERE id = ?`, id,
	).Scan(&action.ID, &action.SessionID, &action.Tool, &args, &action.ToolCallID,
		&action.Summary, &action.Status, &action.CreatedAt, &action.ExpiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrActionNotFound
	}
	if err != nil {
		return nil, err
	}
	action.Args = json.RawMessage(args)
	return &action, nil
}

func (s *Service) pendingForSession(ctx context.Context, sessionID int64) (*PendingAction, error) {
	var action PendingAction
	var args string
	err := s.db.QueryRowContext(ctx,
		`SELECT id, session_id, tool_name, args, tool_call_id, summary, status, created_at, expires_at
		 FROM pending_actions
		 WHERE session_id = ? AND status = 'pending'
		 ORDER BY created_at DESC, id DESC LIMIT 1`, sessionID,
	).Scan(&action.ID, &action.SessionID, &action.Tool, &args, &action.ToolCallID,
		&action.Summary, &action.Status, &action.CreatedAt, &action.ExpiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	action.Args = json.RawMessage(args)
	return &action, nil
}

func (s *Service) resolveAction(ctx context.Context, id, status string) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE pending_actions SET status = ? WHERE id = ? AND status = 'pending'`, status, id)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrActionUsed
	}
	if status != "pending" {
		_, err = s.db.ExecContext(ctx,
			`UPDATE chat_messages SET status = 'done'
			 WHERE session_id = (SELECT session_id FROM pending_actions WHERE id = ?)
			   AND status = 'pending_confirm'`, id)
	}
	return err
}

func (s *Service) actionMessageID(ctx context.Context, sessionID int64) int64 {
	var id int64
	_ = s.db.QueryRowContext(ctx,
		`SELECT id FROM chat_messages WHERE session_id = ? ORDER BY id DESC LIMIT 1`, sessionID,
	).Scan(&id)
	return id
}

func newActionID() string {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return fmt.Sprintf("a%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(buf)
}

func expiredAt(value string) bool {
	t, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		return true
	}
	return !time.Now().Before(t)
}

func runeLen(v string) int { return utf8.RuneCountInString(v) }

func truncateRunes(v string, max int) string {
	runes := []rune(v)
	if len(runes) <= max {
		return v
	}
	return string(runes[:max])
}
