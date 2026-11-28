package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/cn-maul/todo/internal/buildinfo"
	"github.com/cn-maul/todo/internal/task"
)

const (
	titleMax           = task.MaxTitle
	nextStepMax        = task.MaxNextStep
	subtaskTitleMax    = task.MaxSubtaskTitle
	subtasksPerTask    = task.MaxSubtasksPerTask
	statusCheckTimeout = 2 * time.Second
)

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"status":      "ok",
		"version":     s.version,
		"api_version": buildinfo.APIVersion,
	})
}

func (s *Server) status(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), statusCheckTimeout)
	defer cancel()

	dbOK := true
	if err := s.db.PingContext(ctx); err != nil {
		dbOK = false
		s.log.Error("database ping failed", "request_id", requestIDFrom(r.Context()), "error", err)
	}

	taskCount := 0
	if dbOK {
		if err := s.db.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM tasks WHERE deleted_at IS NULL`,
		).Scan(&taskCount); err != nil {
			dbOK = false
			s.log.Error("task count failed", "request_id", requestIDFrom(r.Context()), "error", err)
		}
	}

	state := "ok"
	if !dbOK {
		state = "degraded"
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"status":      state,
		"version":     s.version,
		"api_version": buildinfo.APIVersion,
		"db":          map[string]any{"ok": dbOK},
		"llm":         s.llmStatus(ctx, r),
		"stats":       map[string]any{"tasks": taskCount},
	})
}

func (s *Server) meta(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"api_version":    buildinfo.APIVersion,
		"server_version": s.version,
		"capabilities": []string{
			"tasks", "subtasks", "audit_logs", "incremental_sync",
			"llm_settings", "usage", "token_rotation",
			"chat", "sse", "chat_confirm",
		},
		"limits": map[string]any{
			"title_max":              titleMax,
			"next_step_max":          nextStepMax,
			"subtask_title_max":      subtaskTitleMax,
			"subtasks_per_task":      subtasksPerTask,
			"reason_max":             task.MaxReason,
			"log_limit_max":          task.MaxLogLimit,
			"body_max_bytes":         maxBodyBytes,
			"max_iterations":         s.cfg.MaxIterations,
			"chat_message_max":       8000,
			"chat_session_list_max":  100,
			"pending_action_ttl_sec": 600,
		},
		"auth": map[string]any{
			"scheme":         "bearer",
			"managed_by_env": s.cfg.Token != "",
		},
	})
}

func (s *Server) llmStatus(ctx context.Context, r *http.Request) map[string]any {
	pub, err := s.llm.Public(ctx)
	if err != nil {
		s.log.Error("LLM settings read failed", "request_id", requestIDFrom(r.Context()), "error", err)
	}
	return map[string]any{
		"configured":   pub.Configured && err == nil,
		"source":       sourceOrNone(pub.Source),
		"provider":     pub.Provider,
		"endpoint":     pub.Endpoint,
		"model":        pub.Model,
		"protocol":     pub.Protocol,
		"api_key_set":  pub.APIKeySet,
		"api_key_hint": pub.APIKeyHint,
	}
}

func sourceOrNone(source string) string {
	if source == "" {
		return "none"
	}
	return source
}

func (s *Server) apiNotFound(w http.ResponseWriter, r *http.Request) {
	writeError(w, http.StatusNotFound, "not_found", "endpoint not found")
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	// API responses may contain task/chat data and settings hints; never let a
	// browser or intermediary cache them.
	if w.Header().Get("Cache-Control") == "" {
		w.Header().Set("Cache-Control", "no-store")
	}
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]any{
		"error": map[string]string{"code": code, "message": message},
	})
}
