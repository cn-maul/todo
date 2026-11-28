// Package chat implements persisted conversations and the tool-using agent
// loop on top of the task service and rosetta.
package chat

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/cn-maul/todo/internal/task"
)

// Session is one conversation.
type Session struct {
	ID        int64  `json:"id"`
	Title     string `json:"title"`
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
}

// StoredToolCall is the persisted form of an assistant tool call.
type StoredToolCall struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Arguments string `json:"args"`
}

// StoredBlock is an assistant content block kept for replay. It mirrors the
// rosetta block fields that matter across a tool round-trip, including sealed
// reasoning that must be returned to the same provider unchanged.
type StoredBlock struct {
	Type        string `json:"type"`
	Text        string `json:"text,omitempty"`
	ToolCallID  string `json:"tool_call_id,omitempty"`
	ToolName    string `json:"tool_name,omitempty"`
	Arguments   string `json:"arguments,omitempty"`
	Thinking    string `json:"thinking,omitempty"`
	Signature   string `json:"signature,omitempty"`
	Sealed      string `json:"sealed,omitempty"`
	SealedBy    string `json:"sealed_by,omitempty"`
	ReasoningID string `json:"reasoning_id,omitempty"`
}

// Message is one persisted conversation message.
type Message struct {
	ID         int64            `json:"id"`
	SessionID  int64            `json:"session_id"`
	Role       string           `json:"role"`
	Content    string           `json:"content"`
	ToolCalls  []StoredToolCall `json:"-"`
	Blocks     []StoredBlock    `json:"-"`
	ToolCallID string           `json:"-"`
	Status     string           `json:"-"`
	CreatedAt  string           `json:"created_at"`
}

// PendingAction is a dangerous tool call waiting for explicit confirmation.
// It is safe to serialize: it contains only tool arguments.
type PendingAction struct {
	ID         string          `json:"action_id"`
	SessionID  int64           `json:"session_id"`
	Tool       string          `json:"tool"`
	Args       json.RawMessage `json:"args"`
	ToolCallID string          `json:"tool_call_id,omitempty"`
	Summary    string          `json:"summary"`
	Status     string          `json:"status,omitempty"`
	CreatedAt  string          `json:"created_at,omitempty"`
	ExpiresAt  string          `json:"expires_at,omitempty"`
}

// SubtaskView is the API-facing checklist item.
type SubtaskView struct {
	ID        int64  `json:"id"`
	Title     string `json:"title"`
	Done      bool   `json:"done"`
	SortOrder int    `json:"sort_order"`
}

// TaskView is the API-facing task, including its subtasks.
type TaskView struct {
	ID            int64         `json:"id"`
	Ref           string        `json:"ref"`
	Title         string        `json:"title"`
	Status        task.Status   `json:"status"`
	NextStep      string        `json:"next_step"`
	BlockedReason string        `json:"blocked_reason"`
	CancelReason  string        `json:"cancel_reason"`
	SubtaskTotal  int           `json:"subtask_total"`
	SubtaskDone   int           `json:"subtask_done"`
	CreatedAt     string        `json:"created_at"`
	UpdatedAt     string        `json:"updated_at"`
	CompletedAt   *string       `json:"completed_at"`
	DeletedAt     *string       `json:"deleted_at"`
	Subtasks      []SubtaskView `json:"subtasks"`
}

// ValidationError maps to HTTP 400.
type ValidationError struct {
	Field   string
	Message string
}

func (e *ValidationError) Error() string { return e.Message }

// ErrBusy means another generation is running in the same session.
var ErrBusy = errors.New("a generation is already running in this session")

// ErrSessionNotFound means the conversation does not exist.
var ErrSessionNotFound = errors.New("chat session not found")

// ErrActionNotFound means the confirmation id is unknown.
var ErrActionNotFound = errors.New("pending action not found")

// ErrActionUsed means the confirmation was already resolved.
var ErrActionUsed = errors.New("pending action was already used")

// ErrActionExpired means the confirmation window elapsed.
var ErrActionExpired = errors.New("pending action expired")

// ErrDuplicateRequest means the client reused a request_id for the same
// session; the first submission is authoritative and must not be repeated.
var ErrDuplicateRequest = errors.New("duplicate chat request")

// ErrAwaitingConfirmation blocks a new user message until the prior action is
// confirmed or rejected.
type ErrAwaitingConfirmation struct {
	Action PendingAction
}

func (e *ErrAwaitingConfirmation) Error() string {
	return "a pending action must be confirmed first"
}

func toTaskView(t *task.Task) *TaskView {
	out := &TaskView{
		ID:            t.ID,
		Ref:           t.Ref,
		Title:         t.Title,
		Status:        t.Status,
		NextStep:      t.NextStep,
		BlockedReason: t.BlockedReason,
		CancelReason:  t.CancelReason,
		SubtaskTotal:  t.SubtaskTotal,
		SubtaskDone:   t.SubtaskDone,
		CreatedAt:     t.CreatedAt,
		UpdatedAt:     t.UpdatedAt,
		CompletedAt:   t.CompletedAt,
		DeletedAt:     t.DeletedAt,
		Subtasks:      make([]SubtaskView, 0, len(t.Subtasks)),
	}
	for _, st := range t.Subtasks {
		out.Subtasks = append(out.Subtasks, SubtaskView{
			ID:        st.ID,
			Title:     st.Title,
			Done:      st.Done,
			SortOrder: st.SortOrder,
		})
	}
	return out
}

func taskActionFor(name string) string {
	switch name {
	case "create_task":
		return "created"
	case "update_task":
		return "updated"
	case "complete_task":
		return "completed"
	case "block_task":
		return "blocked"
	case "unblock_task":
		return "unblocked"
	case "cancel_task":
		return "cancelled"
	case "delete_task":
		return "deleted"
	case "restore_task":
		return "restored"
	case "reopen_task":
		return "reopened"
	case "add_subtask", "update_subtask", "set_subtask_done", "delete_subtask":
		return "updated"
	default:
		return ""
	}
}

func invalid(field, message string) error {
	return &ValidationError{Field: field, Message: fmt.Sprintf("%s: %s", field, message)}
}
