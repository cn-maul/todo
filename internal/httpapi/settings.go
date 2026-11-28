package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/cn-maul/todo/internal/settings"
	"github.com/cn-maul/todo/internal/token"
)

const llmRequestTimeout = 45 * time.Second

func (s *Server) getLLMSettings(w http.ResponseWriter, r *http.Request) {
	pub, err := s.llm.Public(r.Context())
	if err != nil {
		s.settingsError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, pub)
}

func (s *Server) updateLLMSettings(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Provider string `json:"provider"`
		Endpoint string `json:"endpoint"`
		Model    string `json:"model"`
		Protocol string `json:"protocol"`
		APIKey   string `json:"api_key"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	pub, err := s.llm.Save(r.Context(), settings.SaveInput{
		Provider: body.Provider,
		Endpoint: body.Endpoint,
		Model:    body.Model,
		Protocol: body.Protocol,
		APIKey:   body.APIKey,
	})
	if err != nil {
		s.settingsError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, pub)
}

func (s *Server) clearLLMSettings(w http.ResponseWriter, r *http.Request) {
	if err := s.llm.Clear(r.Context()); err != nil {
		s.settingsError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) probeLLM(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Endpoint string `json:"endpoint"`
		APIKey   string `json:"api_key"`
		Protocol string `json:"protocol"`
		Model    string `json:"model"`
		Force    bool   `json:"force"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), llmRequestTimeout)
	defer cancel()
	result, err := s.llm.Probe(ctx, settings.ProbeInput{
		Endpoint: body.Endpoint,
		APIKey:   body.APIKey,
		Protocol: body.Protocol,
		Model:    body.Model,
		Force:    body.Force,
	})
	if err != nil {
		s.recordLLMAudit(r, "llm_probe_failed", body.Endpoint, body.Model)
		s.settingsError(w, r, err)
		return
	}
	s.recordLLMAudit(r, "llm_probe", body.Endpoint, body.Model)
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) testLLM(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Endpoint string `json:"endpoint"`
		APIKey   string `json:"api_key"`
		Protocol string `json:"protocol"`
		Model    string `json:"model"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), llmRequestTimeout)
	defer cancel()
	result, err := s.llm.Test(ctx, settings.ProbeInput{
		Endpoint: body.Endpoint,
		APIKey:   body.APIKey,
		Protocol: body.Protocol,
		Model:    body.Model,
	})
	if err != nil {
		s.recordLLMAudit(r, "llm_test_failed", body.Endpoint, body.Model)
		s.settingsError(w, r, err)
		return
	}
	action := "llm_test"
	if !result.OK {
		action = "llm_test_failed"
	}
	s.recordLLMAudit(r, action, body.Endpoint, body.Model)
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) llmUsage(w http.ResponseWriter, r *http.Request) {
	days := 30
	if v := r.URL.Query().Get("days"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid_request", "days must be an integer")
			return
		}
		days = n
	}
	summary, err := s.llm.Usage(r.Context(), days)
	if err != nil {
		s.settingsError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, summary)
}

func (s *Server) setupStatus(w http.ResponseWriter, r *http.Request) {
	pub, err := s.llm.Public(r.Context())
	out := map[string]any{
		"token_valid":          true,
		"token_managed_by_env": s.cfg.Token != "",
		"llm_configured":       false,
		"llm_source":           sourceOrNone(pub.Source),
		"app_version":          s.version,
	}
	if err != nil {
		out["llm_error"] = settingsErrorMessage(err)
	} else {
		out["llm_configured"] = pub.Configured
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) rotateToken(w http.ResponseWriter, r *http.Request) {
	newToken, err := token.Rotate(s.cfg.DataDir, s.cfg.Token)
	if err != nil {
		if errors.Is(err, token.ErrEnvManaged) {
			writeError(w, http.StatusConflict, "token_managed_by_env",
				"TODO_TOKEN is set; change the environment variable to rotate the token")
			return
		}
		s.log.Error("token rotation failed",
			"request_id", requestIDFrom(r.Context()),
			"error", err,
		)
		writeError(w, http.StatusInternalServerError, "internal", "token rotation failed")
		return
	}
	s.setToken(newToken)
	if err := s.llm.RecordAudit(r.Context(), "token_rotated", "轮换 API Token"); err != nil {
		s.log.Error("token rotation audit failed",
			"request_id", requestIDFrom(r.Context()),
			"error", err,
		)
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	writeJSON(w, http.StatusOK, map[string]string{"token": newToken})
}

func (s *Server) settingsError(w http.ResponseWriter, r *http.Request, err error) {
	var ve *settings.ValidationError
	var ue *settings.UpstreamError
	switch {
	case errors.As(err, &ve):
		writeError(w, http.StatusBadRequest, "invalid_request", ve.Message)
	case errors.As(err, &ue):
		writeError(w, http.StatusBadGateway, "llm_upstream_error", ue.Message)
	case errors.Is(err, settings.ErrNotConfigured):
		writeError(w, http.StatusServiceUnavailable, "llm_not_configured", "LLM is not configured")
	case errors.Is(err, settings.ErrStoredKeyUnavailable):
		writeError(w, http.StatusInternalServerError, "llm_key_unavailable",
			"stored LLM configuration cannot be decrypted; clear it or save a new API key")
	case errors.Is(err, context.DeadlineExceeded):
		writeError(w, http.StatusBadGateway, "llm_upstream_error", "LLM request timed out")
	default:
		s.log.Error("settings request failed",
			"request_id", requestIDFrom(r.Context()),
			"error", err,
		)
		writeError(w, http.StatusInternalServerError, "internal", "internal server error")
	}
}

// recordLLMAudit logs probe/test activity. The detail never contains the API
// key and strips URL userinfo/query in case a malformed endpoint was supplied.
func (s *Server) recordLLMAudit(r *http.Request, action, endpoint, model string) {
	parts := make([]string, 0, 2)
	if safe := safeAuditEndpoint(endpoint); safe != "" {
		parts = append(parts, safe)
	}
	if model != "" {
		parts = append(parts, model)
	}
	detail := action
	if len(parts) > 0 {
		detail += "：" + strings.Join(parts, " / ")
	}
	if err := s.llm.RecordAudit(r.Context(), action, detail); err != nil {
		s.log.Warn("LLM audit write failed",
			"request_id", requestIDFrom(r.Context()), "action", action, "error", err)
	}
}

func safeAuditEndpoint(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	u.User = nil
	u.RawQuery = ""
	u.Fragment = ""
	out := []rune(u.String())
	if len(out) > 300 {
		out = out[:300]
	}
	return string(out)
}

func settingsErrorMessage(err error) string {
	if errors.Is(err, settings.ErrStoredKeyUnavailable) {
		return "stored LLM configuration cannot be decrypted; clear it or save a new API key"
	}
	msg := []rune(err.Error())
	if len(msg) > 500 {
		msg = msg[:500]
	}
	return fmt.Sprintf("LLM settings unavailable: %s", string(msg))
}
