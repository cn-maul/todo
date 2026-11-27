package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/cn-maul/todo/internal/chat"
	"github.com/cn-maul/todo/internal/settings"
)

const sseHeartbeat = 15 * time.Second

func (s *Server) listChatSessions(w http.ResponseWriter, r *http.Request) {
	limit := 50
	if v := r.URL.Query().Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 100 {
			writeError(w, http.StatusBadRequest, "invalid_request", "limit must be between 1 and 100")
			return
		}
		limit = n
	}
	items, err := s.chat.ListSessions(r.Context(), limit)
	if err != nil {
		s.chatError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) createChatSession(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Title string `json:"title"`
	}
	if !decodeOptionalJSON(w, r, &body) {
		return
	}
	session, err := s.chat.CreateSession(r.Context(), body.Title)
	if err != nil {
		s.chatError(w, r, err)
		return
	}
	w.Header().Set("Location", fmt.Sprintf("/api/v1/chat/sessions/%d", session.ID))
	writeJSON(w, http.StatusCreated, session)
}

func (s *Server) listChatMessages(w http.ResponseWriter, r *http.Request) {
	id, ok := parsePathID(w, r, "id")
	if !ok {
		return
	}
	items, err := s.chat.ListMessages(r.Context(), id)
	if err != nil {
		s.chatError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) sendChatMessage(w http.ResponseWriter, r *http.Request) {
	id, ok := parsePathID(w, r, "id")
	if !ok {
		return
	}
	var body struct {
		Content string `json:"content"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	turn, err := s.chat.BeginTurn(r.Context(), id, body.Content)
	if err != nil {
		s.chatError(w, r, err)
		return
	}
	defer turn.Close()

	stream, err := newSSEWriter(w)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", "streaming unsupported")
		return
	}
	stop := startHeartbeat(stream)
	defer stop()

	if err := turn.Run(stream); err != nil && r.Context().Err() == nil {
		s.log.Warn("chat stream ended with error",
			"request_id", requestIDFrom(r.Context()), "session_id", id, "error", err)
	}
}

func (s *Server) confirmChatAction(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ActionID string `json:"action_id"`
		Approve  *bool  `json:"approve"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if body.Approve == nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "approve is required")
		return
	}
	turn, err := s.chat.BeginConfirm(r.Context(), body.ActionID, *body.Approve)
	if err != nil {
		s.chatError(w, r, err)
		return
	}
	defer turn.Close()

	stream, err := newSSEWriter(w)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", "streaming unsupported")
		return
	}
	stop := startHeartbeat(stream)
	defer stop()

	if err := turn.Confirm(stream); err != nil && r.Context().Err() == nil {
		s.log.Warn("chat confirm stream ended with error",
			"request_id", requestIDFrom(r.Context()), "action_id", body.ActionID, "error", err)
	}
}

func (s *Server) cancelChat(w http.ResponseWriter, r *http.Request) {
	id, ok := parsePathID(w, r, "id")
	if !ok {
		return
	}
	s.chat.Cancel(id)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) chatError(w http.ResponseWriter, r *http.Request, err error) {
	var ve *chat.ValidationError
	var awaiting *chat.ErrAwaitingConfirmation
	var sve *settings.ValidationError
	var upstream *settings.UpstreamError
	switch {
	case errors.As(err, &ve):
		writeError(w, http.StatusBadRequest, "invalid_request", ve.Message)
	case errors.As(err, &sve):
		writeError(w, http.StatusBadRequest, "invalid_request", sve.Message)
	case errors.As(err, &awaiting):
		writeJSON(w, http.StatusConflict, map[string]any{
			"error": map[string]string{
				"code":    "awaiting_confirmation",
				"message": "请先确认或取消上一条待确认操作",
			},
			"action": awaiting.Action,
		})
	case errors.Is(err, chat.ErrBusy):
		writeError(w, http.StatusConflict, "chat_busy", "该会话正在生成回复")
	case errors.Is(err, chat.ErrSessionNotFound):
		writeError(w, http.StatusNotFound, "not_found", "session not found")
	case errors.Is(err, chat.ErrActionNotFound):
		writeError(w, http.StatusNotFound, "not_found", "pending action not found")
	case errors.Is(err, chat.ErrActionUsed):
		writeError(w, http.StatusConflict, "action_used", "该操作已经处理过了")
	case errors.Is(err, chat.ErrActionExpired):
		writeError(w, http.StatusConflict, "action_expired", "确认已过期，请重新发起操作")
	case errors.Is(err, settings.ErrNotConfigured):
		writeError(w, http.StatusServiceUnavailable, "llm_not_configured", "请先在设置中配置 LLM")
	case errors.Is(err, settings.ErrStoredKeyUnavailable):
		writeError(w, http.StatusInternalServerError, "llm_key_unavailable", "已保存的 API Key 无法解密，请重新配置")
	case errors.As(err, &upstream):
		writeError(w, http.StatusBadGateway, "llm_upstream_error", upstream.Message)
	default:
		s.log.Error("chat request failed",
			"request_id", requestIDFrom(r.Context()), "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "internal server error")
	}
}

type sseWriter struct {
	mu sync.Mutex
	w  http.ResponseWriter
	f  http.Flusher
}

func newSSEWriter(w http.ResponseWriter) (*sseWriter, error) {
	f, ok := w.(http.Flusher)
	if !ok {
		return nil, errors.New("response writer does not support flushing")
	}
	h := w.Header()
	h.Set("Content-Type", "text/event-stream; charset=utf-8")
	h.Set("Cache-Control", "no-cache, no-transform")
	h.Set("X-Accel-Buffering", "no")
	h.Set("Connection", "keep-alive")
	w.WriteHeader(http.StatusOK)
	f.Flush()
	return &sseWriter{w: w, f: f}, nil
}

func (s *sseWriter) Emit(event string, data any) error {
	payload, err := json.Marshal(data)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := fmt.Fprintf(s.w, "event: %s\ndata: %s\n\n", event, payload); err != nil {
		return err
	}
	s.f.Flush()
	return nil
}

func (s *sseWriter) ping() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := io.WriteString(s.w, ": ping\n\n"); err != nil {
		return err
	}
	s.f.Flush()
	return nil
}

func startHeartbeat(stream *sseWriter) func() {
	done := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		ticker := time.NewTicker(sseHeartbeat)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				if stream.ping() != nil {
					return
				}
			case <-done:
				return
			}
		}
	}()
	return func() {
		close(done)
		wg.Wait()
	}
}
