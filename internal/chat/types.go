// Package chat implements persisted conversations and a synchronous
// tool-using agent loop on top of the task service and rosetta.
package chat

// Session is one conversation.
type Session struct {
	ID        int64  `json:"id"`
	Title     string `json:"title"`
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
}

// Message is one persisted conversation message (final text only; tool
// traffic lives inside a single turn and is never stored).
type Message struct {
	ID        int64  `json:"id"`
	SessionID int64  `json:"session_id"`
	Role      string `json:"role"`
	Content   string `json:"content"`
	CreatedAt string `json:"created_at"`
}

// Role values stored in chat_messages.
const (
	RoleUser      = "user"
	RoleAssistant = "assistant"
)
