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
	"github.com/cn-maul/todo/internal/settings"
	"github.com/cn-maul/todo/internal/task"
	webui "github.com/cn-maul/todo/web"
)

// Server holds the dependencies shared by handlers.
type Server struct {
	cfg     config.Config
	db      *sql.DB
	log     *slog.Logger
	version string
	tasks   *task.Service
	llm     *settings.Service
	chat    *chat.Service

	tokenMu sync.RWMutex
	token   string
}

// New builds the full HTTP handler.
func New(cfg config.Config, db *sql.DB, log *slog.Logger, version, token string) http.Handler {
	tasks := task.NewService(db)
	llm := settings.NewService(db, log)
	s := &Server{
		cfg:     cfg,
		db:      db,
		log:     log,
		version: version,
		token:   token,
		tasks:   tasks,
		llm:     llm,
		chat:    chat.NewService(db, tasks, llm, cfg.MaxIterations),
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", s.health)

	mux.Handle("GET /api/v1/tasks", s.protected(s.listTasks))
	mux.Handle("POST /api/v1/tasks", s.protected(s.createTask))
	mux.Handle("PATCH /api/v1/tasks/{id}", s.protected(s.updateTask))
	mux.Handle("DELETE /api/v1/tasks/{id}", s.protected(s.deleteTask))

	mux.Handle("GET /api/v1/chat/sessions", s.protected(s.listChatSessions))
	mux.Handle("POST /api/v1/chat/sessions", s.protected(s.createChatSession))
	mux.Handle("DELETE /api/v1/chat/sessions/{id}", s.protected(s.deleteChatSession))
	mux.Handle("GET /api/v1/chat/sessions/{id}/messages", s.protected(s.listChatMessages))
	mux.Handle("POST /api/v1/chat/sessions/{id}/messages", s.protected(s.sendChatMessage))

	mux.Handle("GET /api/v1/settings/llm", s.protected(s.getLLMSettings))
	mux.Handle("POST /api/v1/settings/llm/test", s.protected(s.testLLMSettings))
	mux.Handle("PUT /api/v1/settings/llm", s.protected(s.updateLLMSettings))
	mux.Handle("DELETE /api/v1/settings/llm", s.protected(s.clearLLMSettings))

	mux.HandleFunc("/api/", s.apiNotFound)
	mux.Handle("/", webui.Handler())

	var h http.Handler = mux
	h = securityHeaders(h)
	h = limitBody(maxBodyBytes, h)
	h = s.recoverPanic(h)
	h = s.logRequests(h)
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
