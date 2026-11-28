// Package httpapi wires the HTTP surface: middleware, REST handlers and the
// embedded web UI.
package httpapi

import (
	"database/sql"
	"log/slog"
	"net/http"
	"sync"

	"github.com/cn-maul/todo/internal/chat"
	"github.com/cn-maul/todo/internal/config"
	"github.com/cn-maul/todo/internal/secret"
	"github.com/cn-maul/todo/internal/settings"
	"github.com/cn-maul/todo/internal/task"
	webui "github.com/cn-maul/todo/web"
)

// Server holds the dependencies shared by handlers.
type Server struct {
	cfg         config.Config
	db          *sql.DB
	log         *slog.Logger
	version     string
	tasks       *task.Service
	llm         *settings.Service
	chat        *chat.Service
	chatLimiter *chatRateLimiter

	tokenMu sync.RWMutex
	token   string
}

// New builds the full HTTP handler.
func New(cfg config.Config, db *sql.DB, log *slog.Logger, version, token string, keyring *secret.Keyring) http.Handler {
	tasks := task.NewService(db)
	llm := settings.NewService(db, keyring, cfg, log)
	var limiter *chatRateLimiter
	if rl, err := config.ParseRateLimit(cfg.RateLimitChat); err != nil {
		log.Warn("invalid TODO_RATE_LIMIT_CHAT; chat rate limiting disabled",
			"value", cfg.RateLimitChat, "error", err)
	} else {
		limiter = newChatRateLimiter(rl)
	}
	s := &Server{
		cfg:         cfg,
		db:          db,
		log:         log,
		version:     version,
		token:       token,
		tasks:       tasks,
		llm:         llm,
		chat:        chat.NewService(db, tasks, llm, cfg, log),
		chatLimiter: limiter,
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/health", s.health)
	mux.Handle("GET /api/v1/status", s.protected(s.status))
	mux.Handle("GET /api/v1/meta", s.protected(s.meta))

	mux.Handle("GET /api/v1/tasks", s.protected(s.listTasks))
	mux.Handle("POST /api/v1/tasks", s.protected(s.createTask))
	mux.Handle("GET /api/v1/tasks/{ref}", s.protected(s.getTask))
	mux.Handle("PATCH /api/v1/tasks/{ref}", s.protected(s.updateTask))
	mux.Handle("DELETE /api/v1/tasks/{ref}", s.protected(s.deleteTask))
	mux.Handle("DELETE /api/v1/tasks/{ref}/purge", s.protected(s.purgeTask))
	mux.Handle("POST /api/v1/tasks/{ref}/complete", s.protected(s.completeTask))
	mux.Handle("POST /api/v1/tasks/{ref}/block", s.protected(s.blockTask))
	mux.Handle("POST /api/v1/tasks/{ref}/unblock", s.protected(s.unblockTask))
	mux.Handle("POST /api/v1/tasks/{ref}/cancel", s.protected(s.cancelTask))
	mux.Handle("POST /api/v1/tasks/{ref}/restore", s.protected(s.restoreTask))
	mux.Handle("POST /api/v1/tasks/{ref}/reopen", s.protected(s.reopenTask))
	mux.Handle("POST /api/v1/tasks/{ref}/subtasks", s.protected(s.addSubtask))
	mux.Handle("PATCH /api/v1/subtasks/{id}", s.protected(s.updateSubtask))
	mux.Handle("DELETE /api/v1/subtasks/{id}", s.protected(s.deleteSubtask))
	mux.Handle("GET /api/v1/logs", s.protected(s.listLogs))

	mux.Handle("GET /api/v1/chat/sessions", s.protected(s.listChatSessions))
	mux.Handle("POST /api/v1/chat/sessions", s.protected(s.createChatSession))
	mux.Handle("GET /api/v1/chat/sessions/{id}/messages", s.protected(s.listChatMessages))
	mux.Handle("GET /api/v1/chat/sessions/{id}/pending", s.protected(s.getPendingAction))
	mux.Handle("POST /api/v1/chat/sessions/{id}/messages", s.protected(s.chatRateLimited(s.sendChatMessage)))
	mux.Handle("POST /api/v1/chat/sessions/{id}/cancel", s.protected(s.cancelChat))
	mux.Handle("POST /api/v1/chat/confirm", s.protected(s.chatRateLimited(s.confirmChatAction)))

	mux.Handle("GET /api/v1/settings/llm", s.protected(s.getLLMSettings))
	mux.Handle("PUT /api/v1/settings/llm", s.protected(s.updateLLMSettings))
	mux.Handle("DELETE /api/v1/settings/llm", s.protected(s.clearLLMSettings))
	mux.Handle("POST /api/v1/settings/llm/probe", s.protected(s.probeLLM))
	mux.Handle("POST /api/v1/settings/llm/test", s.protected(s.testLLM))
	mux.Handle("GET /api/v1/settings/llm/usage", s.protected(s.llmUsage))
	mux.Handle("GET /api/v1/setup/status", s.protected(s.setupStatus))
	mux.Handle("POST /api/v1/token/rotate", s.protected(s.rotateToken))

	mux.HandleFunc("/api/", s.apiNotFound)
	mux.Handle("/", webui.Handler())

	var h http.Handler = mux
	h = securityHeaders(h)
	h = limitBody(maxBodyBytes, h)
	h = s.recoverPanic(h)
	h = s.logRequests(h)
	h = requestID(h)
	return h
}

func (s *Server) protected(h http.HandlerFunc) http.Handler {
	return s.auth(h)
}

func (s *Server) currentToken() string {
	s.tokenMu.RLock()
	defer s.tokenMu.RUnlock()
	return s.token
}

func (s *Server) setToken(tok string) {
	s.tokenMu.Lock()
	s.token = tok
	s.tokenMu.Unlock()
}
