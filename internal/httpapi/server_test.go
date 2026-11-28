package httpapi

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/cn-maul/todo/internal/config"
	"github.com/cn-maul/todo/internal/store"
)

const testToken = "test-token-1234567890abcdef1234"

func newTestServer(t *testing.T) http.Handler {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := store.Migrate(db); err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{MaxIterations: config.DefaultMaxIter}
	return New(cfg, db, slog.New(slog.NewJSONHandler(bytes.NewBuffer(nil), nil)), "test", testToken)
}

func do(t *testing.T, h http.Handler, method, path, token, body string) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	var req *http.Request
	if body != "" {
		req = httptest.NewRequest(method, path, bytes.NewBufferString(body))
	} else {
		req = httptest.NewRequest(method, path, nil)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var out map[string]any
	if rec.Body.Len() > 0 {
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
	}
	return rec, out
}

func TestAuthRequired(t *testing.T) {
	h := newTestServer(t)
	rec, _ := do(t, h, "GET", "/api/v1/tasks", "", "")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("want 401, got %d", rec.Code)
	}
	rec, _ = do(t, h, "GET", "/api/v1/tasks", "wrong-token-aaaaaaaaaaaaaaaaaaaa", "")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("want 401, got %d", rec.Code)
	}
}

func TestTaskCRUD(t *testing.T) {
	h := newTestServer(t)

	rec, body := do(t, h, "POST", "/api/v1/tasks", testToken, `{"title":"买牛奶"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: want 201, got %d: %s", rec.Code, rec.Body.String())
	}
	if body["title"] != "买牛奶" || body["done"] != false {
		t.Fatalf("unexpected task: %v", body)
	}
	id := itoa(int64(body["id"].(float64)))

	rec, _ = do(t, h, "PATCH", "/api/v1/tasks/"+id, testToken, `{"done":true}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("update: want 200, got %d: %s", rec.Code, rec.Body.String())
	}

	rec, body = do(t, h, "GET", "/api/v1/tasks?q=牛奶", testToken, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("list: want 200, got %d", rec.Code)
	}
	items := body["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("want 1 item, got %d", len(items))
	}
	if items[0].(map[string]any)["done"] != true {
		t.Fatalf("update did not persist: %v", items[0])
	}

	rec, _ = do(t, h, "DELETE", "/api/v1/tasks/"+id, testToken, "")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete: want 204, got %d", rec.Code)
	}
	rec, _ = do(t, h, "DELETE", "/api/v1/tasks/"+id, testToken, "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("second delete: want 404, got %d", rec.Code)
	}
}

func TestChatSessionLifecycle(t *testing.T) {
	h := newTestServer(t)

	rec, body := do(t, h, "POST", "/api/v1/chat/sessions", testToken, "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("create session: want 201, got %d", rec.Code)
	}
	id := itoa(int64(body["id"].(float64)))

	// LLM not configured → 400 llm_not_configured.
	rec, body = do(t, h, "POST", "/api/v1/chat/sessions/"+id+"/messages", testToken, `{"content":"帮我建个任务"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("send: want 400, got %d: %s", rec.Code, rec.Body.String())
	}
	errObj := body["error"].(map[string]any)
	if errObj["code"] != "llm_not_configured" {
		t.Fatalf("want llm_not_configured, got %v", errObj)
	}

	rec, _ = do(t, h, "DELETE", "/api/v1/chat/sessions/"+id, testToken, "")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete session: want 204, got %d", rec.Code)
	}
}

func TestHealthNoAuth(t *testing.T) {
	h := newTestServer(t)
	rec, body := do(t, h, "GET", "/health", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("health: want 200, got %d", rec.Code)
	}
	if body["status"] != "ok" {
		t.Fatalf("health body: %s", rec.Body.String())
	}
}

func itoa(v int64) string {
	return strconv.FormatInt(v, 10)
}
