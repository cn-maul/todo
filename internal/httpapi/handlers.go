package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/cn-maul/todo/internal/buildinfo"
	"github.com/cn-maul/todo/internal/chat"
	"github.com/cn-maul/todo/internal/settings"
	"github.com/cn-maul/todo/internal/task"
)

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"status":      "ok",
		"version":     s.version,
		"api_version": buildinfo.APIVersion,
	})
}

func (s *Server) apiNotFound(w http.ResponseWriter, r *http.Request) {
	writeError(w, http.StatusNotFound, "not_found", "endpoint not found")
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]any{
		"error": map[string]string{"code": code, "message": message},
	})
}

// mapError converts service errors into HTTP responses.
func mapError(w http.ResponseWriter, err error) {
	var ve *task.ValidationError
	var sve *settings.ValidationError
	var cve *chat.ValidationError
	var oe *task.OpenSubtasksError
	switch {
	case errors.As(err, &oe):
		writeError(w, http.StatusConflict, "open_subtasks", "还有未完成的子任务，先完成或删除它们")
	case errors.Is(err, task.ErrDepthLimit):
		writeError(w, http.StatusBadRequest, "depth_limit", "子任务下不能再建子任务（最多两级）")
	case errors.As(err, &ve):
		writeError(w, http.StatusBadRequest, "invalid", ve.Message)
	case errors.As(err, &sve):
		writeError(w, http.StatusBadRequest, "invalid", sve.Message)
	case errors.As(err, &cve):
		writeError(w, http.StatusBadRequest, "invalid", cve.Message)
	case errors.Is(err, task.ErrNotFound), errors.Is(err, chat.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "not found")
	case errors.Is(err, chat.ErrLLMNotConfigured):
		writeError(w, http.StatusBadRequest, "llm_not_configured", "请先在设置页配置 LLM")
	case errors.Is(err, settings.ErrNotConfigured):
		writeError(w, http.StatusBadRequest, "llm_not_configured", "请先在设置页配置 LLM")
	default:
		var ue *settings.UpstreamError
		var cue *chat.UpstreamError
		if errors.As(err, &ue) {
			writeError(w, http.StatusBadGateway, "llm_upstream", ue.Message)
			return
		}
		if errors.As(err, &cue) {
			writeError(w, http.StatusBadGateway, "llm_upstream", cue.Message)
			return
		}
		writeError(w, http.StatusInternalServerError, "internal", "internal server error")
	}
}
