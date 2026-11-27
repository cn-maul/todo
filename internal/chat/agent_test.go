package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/cn-maul/todo/internal/config"
	"github.com/cn-maul/todo/internal/secret"
	"github.com/cn-maul/todo/internal/settings"
	"github.com/cn-maul/todo/internal/store"
	"github.com/cn-maul/todo/internal/task"
)

type capturedEvent struct {
	name string
	data map[string]any
}

type collector struct {
	mu     sync.Mutex
	events []capturedEvent
}

func (c *collector) Emit(name string, data any) error {
	var m map[string]any
	switch v := data.(type) {
	case map[string]any:
		m = v
	default:
		raw, _ := json.Marshal(data)
		_ = json.Unmarshal(raw, &m)
	}
	c.mu.Lock()
	c.events = append(c.events, capturedEvent{name: name, data: m})
	c.mu.Unlock()
	return nil
}

func (c *collector) first(name string) map[string]any {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, event := range c.events {
		if event.name == name {
			return event.data
		}
	}
	return nil
}

func (c *collector) count(name string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := 0
	for _, event := range c.events {
		if event.name == name {
			n++
		}
	}
	return n
}

func newTestChat(t *testing.T, handler http.HandlerFunc) (*Service, *task.Service, *settings.Service, func()) {
	t.Helper()
	llmServer := httptest.NewServer(handler)
	db, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	if err := store.Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	keyring, err := secret.New([]byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatalf("keyring: %v", err)
	}
	cfg := config.Config{AllowHTTPLLM: true, MaxIterations: 8}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	llm := settings.NewService(db, keyring, cfg, logger)
	if _, err := llm.Save(context.Background(), settings.SaveInput{
		Endpoint: llmServer.URL + "/v1",
		Model:    "mock-model",
		Protocol: "openai-chat",
		APIKey:   "test-key",
	}); err != nil {
		t.Fatalf("save LLM config: %v", err)
	}
	tasks := task.NewService(db)
	svc := NewService(db, tasks, llm, cfg, logger)
	return svc, tasks, llm, func() {
		_ = db.Close()
		llmServer.Close()
	}
}

func TestAgentCreateAndDeleteConfirmation(t *testing.T) {
	svc, tasks, _, cleanup := newTestChat(t, fakeToolServer)
	defer cleanup()
	ctx := context.Background()

	session, err := svc.CreateSession(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	events := &collector{}
	turn, err := svc.BeginTurn(ctx, session.ID, "帮我建一个任务")
	if err != nil {
		t.Fatalf("BeginTurn: %v", err)
	}
	if _, err := svc.BeginTurn(ctx, session.ID, "第二条"); !errors.Is(err, ErrBusy) {
		t.Fatalf("concurrent turn error = %v, want ErrBusy", err)
	}
	if err := turn.Run(events); err != nil {
		t.Fatalf("Run: %v", err)
	}
	turn.Close()

	if events.count("task") != 1 || events.first("task")["action"] != "created" {
		t.Fatalf("unexpected create events: %+v", events.events)
	}
	created, err := tasks.Get(ctx, "T001")
	if err != nil || created.Title != "测试任务" {
		t.Fatalf("task not created: %+v err=%v", created, err)
	}

	events = &collector{}
	turn, err = svc.BeginTurn(ctx, session.ID, "删除 T001")
	if err != nil {
		t.Fatalf("BeginTurn delete: %v", err)
	}
	if err := turn.Run(events); err != nil {
		t.Fatalf("Run delete: %v", err)
	}
	turn.Close()

	confirm := events.first("confirm")
	if confirm == nil {
		t.Fatalf("no confirm event: %+v", events.events)
	}
	actionID, _ := confirm["action_id"].(string)
	if actionID == "" {
		t.Fatalf("missing action id: %+v", confirm)
	}
	if current, _ := tasks.Get(ctx, "T001"); current.DeletedAt != nil {
		t.Fatal("task was deleted before confirmation")
	}
	if _, err := svc.BeginTurn(ctx, session.ID, "另一条"); err == nil {
		t.Fatal("new message should be blocked while an action is pending")
	} else {
		var awaiting *ErrAwaitingConfirmation
		if !errors.As(err, &awaiting) {
			t.Fatalf("error = %T %v, want ErrAwaitingConfirmation", err, err)
		}
	}

	events = &collector{}
	turn, err = svc.BeginConfirm(ctx, actionID, true)
	if err != nil {
		t.Fatalf("BeginConfirm: %v", err)
	}
	if err := turn.Confirm(events); err != nil {
		t.Fatalf("Confirm: %v", err)
	}
	turn.Close()

	deleted, err := tasks.Get(ctx, "T001")
	if err != nil || deleted.DeletedAt == nil {
		t.Fatalf("task not deleted after confirmation: %+v err=%v", deleted, err)
	}
	if events.first("done")["stop_reason"] != "end_turn" {
		t.Fatalf("confirmation did not resume the loop: %+v", events.events)
	}
	if _, err := svc.BeginConfirm(ctx, actionID, false); !errors.Is(err, ErrActionUsed) {
		t.Fatalf("reused action error = %v, want ErrActionUsed", err)
	}

	// The persisted conversation must pair every tool call with a result so
	// the next turn is valid for the provider.
	messages, err := svc.ListMessages(ctx, session.ID)
	if err != nil {
		t.Fatal(err)
	}
	results := make(map[string]bool)
	var callIDs []string
	for _, message := range messages {
		if message.Role == "tool" {
			results[message.ToolCallID] = true
		}
		for _, call := range message.ToolCalls {
			callIDs = append(callIDs, call.ID)
		}
	}
	for _, id := range callIDs {
		if !results[id] {
			t.Fatalf("tool call %s has no persisted result", id)
		}
	}
}

func TestAgentCompleteRejectsWithOpenSubtasks(t *testing.T) {
	svc, tasks, _, cleanup := newTestChat(t, fakeToolServer)
	defer cleanup()
	ctx := context.Background()

	item, err := tasks.Create(ctx, task.CreateInput{Title: "有子任务"}, "user")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tasks.AddSubtask(ctx, item.Ref, task.SubtaskInput{Title: "未完成"}, "user"); err != nil {
		t.Fatal(err)
	}
	session, err := svc.CreateSession(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	events := &collector{}
	turn, err := svc.BeginTurn(ctx, session.ID, "完成 T001")
	if err != nil {
		t.Fatal(err)
	}
	if err := turn.Run(events); err != nil {
		t.Fatal(err)
	}
	turn.Close()

	confirm := events.first("confirm")
	if confirm == nil {
		t.Fatalf("no confirm event: %+v", events.events)
	}
	actionID, _ := confirm["action_id"].(string)
	events = &collector{}
	turn, err = svc.BeginConfirm(ctx, actionID, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := turn.Confirm(events); err != nil {
		t.Fatal(err)
	}
	turn.Close()

	current, err := tasks.Get(ctx, item.Ref)
	if err != nil || current.Status != task.StatusTodo {
		t.Fatalf("task status = %v err=%v, want todo", current.Status, err)
	}
	if events.first("done")["stop_reason"] != "end_turn" {
		t.Fatalf("rejection did not resume the loop: %+v", events.events)
	}
}

func fakeToolServer(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != "Bearer test-key" {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	var body struct {
		Messages []struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
		Tools []struct {
			Function struct {
				Name string `json:"name"`
			} `json:"function"`
		} `json:"tools"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.WriteHeader(http.StatusOK)

	last := body.Messages[len(body.Messages)-1]
	text := string(last.Content)
	if last.Role == "tool" {
		writeChunk(w, map[string]any{"role": "assistant", "content": ""}, nil, nil)
		writeChunk(w, map[string]any{"content": "处理完成"}, nil, nil)
		writeChunk(w, map[string]any{}, "stop", map[string]any{
			"prompt_tokens": 10, "completion_tokens": 3, "total_tokens": 13,
		})
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
		return
	}

	name, args := "create_task", `{"title":"测试任务","next_step":"验证"}`
	if strings.Contains(text, "删除") {
		name, args = "delete_task", `{"ref":"T001","reason":"测试删除"}`
	} else if strings.Contains(text, "完成") {
		name, args = "complete_task", `{"ref":"T001"}`
	}
	found := false
	for _, tool := range body.Tools {
		if tool.Function.Name == name {
			found = true
		}
	}
	if !found {
		http.Error(w, "tool not offered", http.StatusBadRequest)
		return
	}
	writeChunk(w, map[string]any{
		"role": "assistant",
		"tool_calls": []map[string]any{{
			"index": 0, "id": "call_" + name, "type": "function",
			"function": map[string]any{"name": name, "arguments": ""},
		}},
	}, nil, nil)
	writeChunk(w, map[string]any{
		"tool_calls": []map[string]any{{
			"index": 0, "function": map[string]any{"arguments": args},
		}},
	}, nil, nil)
	writeChunk(w, map[string]any{}, "tool_calls", map[string]any{
		"prompt_tokens": 12, "completion_tokens": 4, "total_tokens": 16,
	})
	_, _ = io.WriteString(w, "data: [DONE]\n\n")
}

func writeChunk(w http.ResponseWriter, delta map[string]any, finish any, usage map[string]any) {
	payload := map[string]any{
		"id":      "chatcmpl-mock",
		"object":  "chat.completion.chunk",
		"created": 1,
		"model":   "mock-model",
		"choices": []map[string]any{{
			"index": 0, "delta": delta, "finish_reason": finish,
		}},
	}
	if usage != nil {
		payload["usage"] = usage
	}
	raw, _ := json.Marshal(payload)
	_, _ = fmt.Fprintf(w, "data: %s\n\n", raw)
}
