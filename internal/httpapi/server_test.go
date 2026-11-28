package httpapi_test

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/cn-maul/todo/internal/config"
	"github.com/cn-maul/todo/internal/httpapi"
	"github.com/cn-maul/todo/internal/secret"
	"github.com/cn-maul/todo/internal/store"
)

const testToken = "test-token-0123456789abcdef0123456789"

func newHandler(t *testing.T) http.Handler {
	t.Helper()
	return newHandlerWithConfig(t, config.Config{MaxIterations: 8, DataDir: t.TempDir()})
}

func newHandlerWithConfig(t *testing.T, cfg config.Config) http.Handler {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if err := store.Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	keyring, err := secret.New([]byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatalf("keyring: %v", err)
	}
	return httpapi.New(cfg, db, logger, "test-version", testToken, keyring)
}

func request(t *testing.T, h http.Handler, method, path, token string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func decode(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode body %q: %v", rec.Body.String(), err)
	}
	return body
}

func TestHealthIsPublic(t *testing.T) {
	h := newHandler(t)
	rec := request(t, h, http.MethodGet, "/api/v1/health", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	body := decode(t, rec)
	if body["status"] != "ok" {
		t.Errorf("status = %v", body["status"])
	}
	if rec.Header().Get("X-Request-ID") == "" {
		t.Error("missing X-Request-ID")
	}
	if !strings.Contains(rec.Header().Get("Content-Security-Policy"), "default-src 'self'") {
		t.Error("missing CSP header")
	}
}

func TestStatusRequiresAuth(t *testing.T) {
	h := newHandler(t)
	rec := request(t, h, http.MethodGet, "/api/v1/status", "")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
	body := decode(t, rec)
	errBody, _ := body["error"].(map[string]any)
	if errBody["code"] != "unauthorized" {
		t.Errorf("code = %v", errBody["code"])
	}

	rec = request(t, h, http.MethodGet, "/api/v1/status", "wrong-token")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong token status = %d, want 401", rec.Code)
	}
}

func TestStatusWithAuth(t *testing.T) {
	h := newHandler(t)
	rec := request(t, h, http.MethodGet, "/api/v1/status", testToken)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", rec.Code, rec.Body.String())
	}
	body := decode(t, rec)
	if body["api_version"] != float64(1) {
		t.Errorf("api_version = %v", body["api_version"])
	}
	db, _ := body["db"].(map[string]any)
	if db["ok"] != true {
		t.Errorf("db.ok = %v", db["ok"])
	}
	llm, _ := body["llm"].(map[string]any)
	if llm["configured"] != false {
		t.Errorf("llm.configured = %v", llm["configured"])
	}
}

func TestMetaDescribesContract(t *testing.T) {
	h := newHandler(t)
	rec := request(t, h, http.MethodGet, "/api/v1/meta", testToken)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", rec.Code, rec.Body.String())
	}
	body := decode(t, rec)
	if body["server_version"] != "test-version" {
		t.Errorf("server_version = %v", body["server_version"])
	}
	caps, _ := body["capabilities"].([]any)
	found := false
	for _, c := range caps {
		if c == "tasks" {
			found = true
		}
	}
	if !found {
		t.Errorf("capabilities missing tasks: %v", caps)
	}
	limits, _ := body["limits"].(map[string]any)
	if limits["subtasks_per_task"] != float64(50) {
		t.Errorf("subtasks_per_task = %v", limits["subtasks_per_task"])
	}
}

func TestUnknownAPIIsJSON404(t *testing.T) {
	h := newHandler(t)
	rec := request(t, h, http.MethodGet, "/api/v1/nope", testToken)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
	body := decode(t, rec)
	errBody, _ := body["error"].(map[string]any)
	if errBody["code"] != "not_found" {
		t.Errorf("code = %v", errBody["code"])
	}
}

func TestSettingsAndTokenRotationHTTP(t *testing.T) {
	h := newHandler(t)

	rec := request(t, h, http.MethodGet, "/api/v1/setup/status", testToken)
	if rec.Code != http.StatusOK {
		t.Fatalf("setup status = %d, body=%s", rec.Code, rec.Body.String())
	}
	setup := decode(t, rec)
	if setup["llm_configured"] != false || setup["llm_source"] != "none" {
		t.Fatalf("unexpected initial setup: %v", setup)
	}

	key := "sk-http-secret-9876"
	rec = requestJSON(t, h, http.MethodPut, "/api/v1/settings/llm", testToken, map[string]any{
		"provider": "test",
		"endpoint": "https://127.0.0.1:8443/v1",
		"model":    "mock-model",
		"protocol": "openai-chat",
		"api_key":  key,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("save settings = %d, body=%s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), key) {
		t.Fatal("save response leaked API key")
	}
	saved := decode(t, rec)
	if saved["api_key_set"] != true || saved["api_key_hint"] != "9876" || saved["source"] != "database" {
		t.Fatalf("unexpected saved settings: %v", saved)
	}

	rec = request(t, h, http.MethodGet, "/api/v1/settings/llm", testToken)
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), key) {
		t.Fatalf("get settings status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = request(t, h, http.MethodGet, "/api/v1/status", testToken)
	llm, _ := decode(t, rec)["llm"].(map[string]any)
	if llm["configured"] != true || llm["source"] != "database" {
		t.Fatalf("status llm = %v", llm)
	}

	rec = request(t, h, http.MethodPost, "/api/v1/token/rotate", testToken)
	if rec.Code != http.StatusOK {
		t.Fatalf("rotate = %d, body=%s", rec.Code, rec.Body.String())
	}
	newToken, _ := decode(t, rec)["token"].(string)
	if len(newToken) < 32 || newToken == testToken {
		t.Fatalf("unexpected rotated token %q", newToken)
	}

	if rec := request(t, h, http.MethodGet, "/api/v1/status", testToken); rec.Code != http.StatusUnauthorized {
		t.Fatalf("old token status = %d, want 401", rec.Code)
	}
	if rec := request(t, h, http.MethodGet, "/api/v1/status", newToken); rec.Code != http.StatusOK {
		t.Fatalf("new token status = %d, body=%s", rec.Code, rec.Body.String())
	}

	rec = request(t, h, http.MethodGet, "/api/v1/logs", newToken)
	logs, _ := decode(t, rec)["items"].([]any)
	actions := make(map[string]bool)
	for _, item := range logs {
		if m, ok := item.(map[string]any); ok {
			actions[m["action"].(string)] = true
		}
	}
	if !actions["llm_settings_updated"] || !actions["token_rotated"] {
		t.Fatalf("missing audit entries: %v", actions)
	}
}

func TestChatSessionHTTP(t *testing.T) {
	h := newHandler(t)

	rec := request(t, h, http.MethodGet, "/api/v1/chat/sessions", testToken)
	if rec.Code != http.StatusOK {
		t.Fatalf("list status = %d body=%s", rec.Code, rec.Body.String())
	}
	if items, _ := decode(t, rec)["items"].([]any); items == nil || len(items) != 0 {
		t.Fatalf("unexpected initial sessions: %s", rec.Body.String())
	}

	rec = request(t, h, http.MethodPost, "/api/v1/chat/sessions", testToken)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create status = %d body=%s", rec.Code, rec.Body.String())
	}
	session := decode(t, rec)
	id, _ := session["id"].(float64)
	if id == 0 {
		t.Fatalf("missing session id: %s", rec.Body.String())
	}

	rec = request(t, h, http.MethodGet,
		"/api/v1/chat/sessions/"+strconv.Itoa(int(id))+"/messages", testToken)
	if rec.Code != http.StatusOK {
		t.Fatalf("messages status = %d body=%s", rec.Code, rec.Body.String())
	}

	body := strings.NewReader(`{"content":"你好"}`)
	req := httptest.NewRequest(http.MethodPost,
		"/api/v1/chat/sessions/"+strconv.Itoa(int(id))+"/messages", body)
	req.Header.Set("Authorization", "Bearer "+testToken)
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("send without LLM status = %d body=%s", rec.Code, rec.Body.String())
	}
	errBody, _ := decode(t, rec)["error"].(map[string]any)
	if errBody["code"] != "llm_not_configured" {
		t.Fatalf("code = %v", errBody["code"])
	}

	rec = request(t, h, http.MethodGet,
		"/api/v1/chat/sessions/"+strconv.Itoa(int(id))+"/pending", testToken)
	if rec.Code != http.StatusOK {
		t.Fatalf("pending status = %d body=%s", rec.Code, rec.Body.String())
	}
	if action := decode(t, rec)["action"]; action != nil {
		t.Fatalf("unexpected pending action: %v", action)
	}
	rec = request(t, h, http.MethodGet, "/api/v1/chat/sessions/999/pending", testToken)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("missing session pending status = %d", rec.Code)
	}

	rec = request(t, h, http.MethodPost,
		"/api/v1/chat/sessions/"+strconv.Itoa(int(id))+"/cancel", testToken)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("cancel status = %d", rec.Code)
	}
}

func TestChatRateLimit(t *testing.T) {
	h := newHandlerWithConfig(t, config.Config{
		MaxIterations: 8,
		DataDir:       t.TempDir(),
		RateLimitChat: "2/min",
	})
	rec := request(t, h, http.MethodPost, "/api/v1/chat/sessions", testToken)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create session status = %d", rec.Code)
	}
	id, _ := decode(t, rec)["id"].(float64)
	path := "/api/v1/chat/sessions/" + strconv.Itoa(int(id)) + "/messages"

	// Both requests reach the handler (which reports the missing LLM config).
	for i := 0; i < 2; i++ {
		rec = requestJSON(t, h, http.MethodPost, path, testToken, map[string]any{"content": "hi"})
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("request %d status = %d, body=%s", i, rec.Code, rec.Body.String())
		}
	}
	rec = requestJSON(t, h, http.MethodPost, path, testToken, map[string]any{"content": "hi"})
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("rate limited status = %d, body=%s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Retry-After") == "" {
		t.Fatal("missing Retry-After header")
	}
	errBody, _ := decode(t, rec)["error"].(map[string]any)
	if errBody["code"] != "rate_limited" {
		t.Fatalf("rate limit code = %v", errBody["code"])
	}
}
