package httpapi_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func requestJSON(t *testing.T, h http.Handler, method, path, token string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatalf("encode body: %v", err)
		}
	}
	req := httptest.NewRequest(method, path, &buf)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func taskBody(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	body := decode(t, rec)
	if _, ok := body["ref"]; !ok {
		t.Fatalf("response is not a task: %v", body)
	}
	return body
}

func TestTaskLifecycle(t *testing.T) {
	h := newHandler(t)

	rec := requestJSON(t, h, http.MethodPost, "/api/v1/tasks", testToken, map[string]any{
		"title":     "写周报",
		"next_step": "整理数据",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create status = %d, body=%s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Location") != "/api/v1/tasks/T001" {
		t.Fatalf("Location = %q", rec.Header().Get("Location"))
	}
	created := taskBody(t, rec)
	if created["ref"] != "T001" || created["title"] != "写周报" || created["status"] != "todo" {
		t.Fatalf("unexpected created task: %v", created)
	}
	if created["completed_at"] != nil || created["deleted_at"] != nil {
		t.Fatalf("new task has non-null lifecycle fields: %v", created)
	}
	if subs, ok := created["subtasks"].([]any); !ok || len(subs) != 0 {
		t.Fatalf("subtasks = %#v", created["subtasks"])
	}

	rec = request(t, h, http.MethodGet, "/api/v1/tasks/T001", testToken)
	if rec.Code != http.StatusOK {
		t.Fatalf("get status = %d, body=%s", rec.Code, rec.Body.String())
	}
	if got := taskBody(t, rec); got["id"] != created["id"] {
		t.Fatalf("get returned a different task: %v", got)
	}

	rec = requestJSON(t, h, http.MethodPatch, "/api/v1/tasks/T001", testToken, map[string]any{
		"title":  "写周报（周五）",
		"status": "active",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("patch status = %d, body=%s", rec.Code, rec.Body.String())
	}
	patched := taskBody(t, rec)
	if patched["title"] != "写周报（周五）" || patched["status"] != "active" {
		t.Fatalf("unexpected patched task: %v", patched)
	}

	rec = requestJSON(t, h, http.MethodPost, "/api/v1/tasks/T001/subtasks", testToken, map[string]any{
		"title": "收集数据",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("add subtask status = %d, body=%s", rec.Code, rec.Body.String())
	}
	sub1 := decode(t, rec)
	if sub1["title"] != "收集数据" || sub1["done"] != false || sub1["sort_order"] != float64(0) {
		t.Fatalf("unexpected subtask: %v", sub1)
	}

	rec = requestJSON(t, h, http.MethodPost, "/api/v1/tasks/T001/subtasks", testToken, map[string]any{
		"title": "发出邮件",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("add second subtask status = %d", rec.Code)
	}
	sub2 := decode(t, rec)
	if sub2["sort_order"] != float64(1) {
		t.Fatalf("unexpected sort order: %v", sub2["sort_order"])
	}

	sub1ID := int64(sub1["id"].(float64))
	rec = requestJSON(t, h, http.MethodPatch, "/api/v1/subtasks/1", testToken, map[string]any{
		"done": true,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("toggle subtask status = %d, body=%s", rec.Code, rec.Body.String())
	}
	if decode(t, rec)["done"] != true {
		t.Fatalf("subtask not ticked")
	}
	if sub1ID != 1 {
		t.Fatalf("unexpected first subtask id %d", sub1ID)
	}

	rec = requestJSON(t, h, http.MethodPost, "/api/v1/tasks/T001/complete", testToken, nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("complete with open subtasks status = %d, body=%s", rec.Code, rec.Body.String())
	}
	conflict := decode(t, rec)
	if conflict["open_subtasks"] != float64(1) {
		t.Fatalf("open_subtasks = %v", conflict["open_subtasks"])
	}
	errBody, _ := conflict["error"].(map[string]any)
	if errBody["code"] != "open_subtasks" {
		t.Fatalf("error code = %v", errBody["code"])
	}

	rec = requestJSON(t, h, http.MethodPost, "/api/v1/tasks/T001/complete", testToken, map[string]any{
		"force": true,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("force complete status = %d, body=%s", rec.Code, rec.Body.String())
	}
	done := taskBody(t, rec)
	if done["status"] != "done" || done["completed_at"] == nil {
		t.Fatalf("not completed: %v", done)
	}
	if done["subtask_total"] != float64(2) || done["subtask_done"] != float64(1) {
		t.Fatalf("unexpected subtask counts: %v", done)
	}

	rec = request(t, h, http.MethodGet, "/api/v1/logs?task=T001", testToken)
	if rec.Code != http.StatusOK {
		t.Fatalf("logs status = %d, body=%s", rec.Code, rec.Body.String())
	}
	logBody := decode(t, rec)
	logs, _ := logBody["items"].([]any)
	if len(logs) < 5 {
		t.Fatalf("expected at least 5 audit entries, got %d", len(logs))
	}
	newest := logs[0].(map[string]any)
	if newest["action"] != "completed" || newest["actor"] != "user" {
		t.Fatalf("unexpected newest log: %v", newest)
	}

	rec = request(t, h, http.MethodGet, "/api/v1/logs?task=T001&limit=1", testToken)
	if rec.Code != http.StatusOK {
		t.Fatalf("paged logs status = %d", rec.Code)
	}
	paged := decode(t, rec)
	if paged["count"] != float64(1) || paged["has_more"] != true {
		t.Fatalf("unexpected paged logs: %v", paged)
	}

	rec = request(t, h, http.MethodDelete, "/api/v1/tasks/T001", testToken)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete status = %d, body=%s", rec.Code, rec.Body.String())
	}
	rec = request(t, h, http.MethodGet, "/api/v1/tasks", testToken)
	list := decode(t, rec)
	if list["count"] != float64(0) {
		t.Fatalf("deleted task still listed: %v", list)
	}
	rec = request(t, h, http.MethodGet, "/api/v1/tasks/T001", testToken)
	deleted := taskBody(t, rec)
	if deleted["deleted_at"] == nil {
		t.Fatalf("deleted_at missing: %v", deleted)
	}
	rec = requestJSON(t, h, http.MethodPost, "/api/v1/tasks/T001/restore", testToken, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("restore status = %d, body=%s", rec.Code, rec.Body.String())
	}
	if taskBody(t, rec)["deleted_at"] != nil {
		t.Fatalf("deleted_at not cleared")
	}
}

func TestTaskBlockAndCancel(t *testing.T) {
	h := newHandler(t)
	rec := requestJSON(t, h, http.MethodPost, "/api/v1/tasks", testToken, map[string]any{"title": "等回复"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create status = %d", rec.Code)
	}

	rec = requestJSON(t, h, http.MethodPost, "/api/v1/tasks/T001/block", testToken, map[string]any{
		"reason": "对方没回",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("block status = %d, body=%s", rec.Code, rec.Body.String())
	}
	if taskBody(t, rec)["blocked_reason"] != "对方没回" {
		t.Fatalf("blocked_reason not set")
	}

	rec = request(t, h, http.MethodPost, "/api/v1/tasks/T001/unblock", testToken)
	if rec.Code != http.StatusOK {
		t.Fatalf("unblock status = %d, body=%s", rec.Code, rec.Body.String())
	}
	if taskBody(t, rec)["blocked_reason"] != "" {
		t.Fatalf("blocked_reason not cleared")
	}

	rec = requestJSON(t, h, http.MethodPost, "/api/v1/tasks/T001/cancel", testToken, map[string]any{
		"reason": "不做了",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("cancel status = %d, body=%s", rec.Code, rec.Body.String())
	}
	cancelled := taskBody(t, rec)
	if cancelled["status"] != "cancelled" || cancelled["cancel_reason"] != "不做了" {
		t.Fatalf("unexpected cancelled task: %v", cancelled)
	}

	rec = requestJSON(t, h, http.MethodPost, "/api/v1/tasks/T001/complete", testToken, map[string]any{"force": true})
	if rec.Code != http.StatusConflict {
		t.Fatalf("complete cancelled status = %d", rec.Code)
	}

	rec = request(t, h, http.MethodGet, "/api/v1/tasks?status=cancelled", testToken)
	body := decode(t, rec)
	if body["count"] != float64(1) {
		t.Fatalf("status filter failed: %v", body)
	}
}

func TestTaskListFilters(t *testing.T) {
	h := newHandler(t)
	for _, body := range []map[string]any{
		{"title": "买牛奶", "next_step": "去超市"},
		{"title": "写代码", "next_step": "买牛奶之后"},
		{"title": "其他", "status": "active"},
	} {
		rec := requestJSON(t, h, http.MethodPost, "/api/v1/tasks", testToken, body)
		if rec.Code != http.StatusCreated {
			t.Fatalf("create status = %d, body=%s", rec.Code, rec.Body.String())
		}
	}

	rec := request(t, h, http.MethodGet, "/api/v1/tasks?q=%E7%89%9B%E5%A5%B6", testToken)
	body := decode(t, rec)
	if body["count"] != float64(2) {
		t.Fatalf("q filter = %v", body)
	}
	if body["server_time"] == "" {
		t.Fatalf("missing server_time")
	}

	rec = request(t, h, http.MethodGet, "/api/v1/tasks?status=active", testToken)
	body = decode(t, rec)
	if body["count"] != float64(1) {
		t.Fatalf("status filter = %v", body)
	}

	rec = request(t, h, http.MethodGet, "/api/v1/tasks?status=bogus", testToken)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid status filter = %d", rec.Code)
	}

	rec = request(t, h, http.MethodGet, "/api/v1/tasks/1", testToken)
	if rec.Code != http.StatusOK {
		t.Fatalf("numeric ref status = %d, body=%s", rec.Code, rec.Body.String())
	}
	if taskBody(t, rec)["ref"] != "T001" {
		t.Fatalf("numeric ref did not resolve to T001")
	}
}

func TestTaskHTTPValidation(t *testing.T) {
	h := newHandler(t)

	rec := request(t, h, http.MethodGet, "/api/v1/tasks", "")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated list = %d", rec.Code)
	}

	rec = requestJSON(t, h, http.MethodPost, "/api/v1/tasks", testToken, map[string]any{})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("empty title = %d, body=%s", rec.Code, rec.Body.String())
	}

	rec = requestJSON(t, h, http.MethodPost, "/api/v1/tasks", testToken, map[string]any{"title": "x", "status": "done"})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("create done = %d", rec.Code)
	}

	rec = requestJSON(t, h, http.MethodPost, "/api/v1/tasks", testToken, map[string]any{"title": "x"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create status = %d", rec.Code)
	}

	rec = requestJSON(t, h, http.MethodPatch, "/api/v1/tasks/T001", testToken, map[string]any{"status": "done"})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("patch to done = %d, body=%s", rec.Code, rec.Body.String())
	}

	rec = requestJSON(t, h, http.MethodPatch, "/api/v1/subtasks/999", testToken, map[string]any{"done": true})
	if rec.Code != http.StatusNotFound {
		t.Fatalf("missing subtask = %d", rec.Code)
	}

	rec = requestJSON(t, h, http.MethodPatch, "/api/v1/subtasks/nope", testToken, map[string]any{"done": true})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad subtask id = %d", rec.Code)
	}

	rec = requestJSON(t, h, http.MethodPost, "/api/v1/tasks/T001/cancel", testToken, map[string]any{})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("cancel without reason = %d", rec.Code)
	}

	rec = request(t, h, http.MethodGet, "/api/v1/tasks?q="+strings.Repeat("a", 201), testToken)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("long q = %d", rec.Code)
	}

	rec = request(t, h, http.MethodGet, "/api/v1/logs?limit=201", testToken)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("large log limit = %d", rec.Code)
	}

	rec = request(t, h, http.MethodGet, "/api/v1/tasks/T999", testToken)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("missing task = %d", rec.Code)
	}

	rec = request(t, h, http.MethodPost, "/api/v1/tasks/T999/complete", testToken)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("complete missing task = %d", rec.Code)
	}
}

func TestSubtaskLimitHTTP(t *testing.T) {
	h := newHandler(t)
	rec := requestJSON(t, h, http.MethodPost, "/api/v1/tasks", testToken, map[string]any{"title": "上限"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create status = %d", rec.Code)
	}
	for i := 0; i < 50; i++ {
		rec = requestJSON(t, h, http.MethodPost, "/api/v1/tasks/T001/subtasks", testToken, map[string]any{
			"title": "sub",
		})
		if rec.Code != http.StatusCreated {
			t.Fatalf("add %d status = %d, body=%s", i, rec.Code, rec.Body.String())
		}
	}
	rec = requestJSON(t, h, http.MethodPost, "/api/v1/tasks/T001/subtasks", testToken, map[string]any{"title": "too many"})
	if rec.Code != http.StatusConflict {
		t.Fatalf("over limit status = %d", rec.Code)
	}
	errBody, _ := decode(t, rec)["error"].(map[string]any)
	if errBody["code"] != "subtask_limit" {
		t.Fatalf("error code = %v", errBody["code"])
	}
}

func TestPurgeTaskEndpoint(t *testing.T) {
	h := newHandler(t)

	rec := requestJSON(t, h, http.MethodPost, "/api/v1/tasks", testToken, map[string]any{"title": "彻底删除"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create status = %d, body=%s", rec.Code, rec.Body.String())
	}
	item := taskBody(t, rec)
	ref, _ := item["ref"].(string)

	// Live tasks cannot be purged; soft-delete first.
	rec = request(t, h, http.MethodDelete, "/api/v1/tasks/"+ref+"/purge", testToken)
	if rec.Code != http.StatusConflict {
		t.Fatalf("purge live status = %d, body=%s", rec.Code, rec.Body.String())
	}
	rec = request(t, h, http.MethodDelete, "/api/v1/tasks/"+ref, testToken)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("soft delete status = %d", rec.Code)
	}
	rec = request(t, h, http.MethodDelete, "/api/v1/tasks/"+ref+"/purge", testToken)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("purge status = %d, body=%s", rec.Code, rec.Body.String())
	}
	rec = request(t, h, http.MethodGet, "/api/v1/tasks/"+ref, testToken)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("purged task status = %d", rec.Code)
	}
	rec = request(t, h, http.MethodGet, "/api/v1/tasks?include_deleted=true", testToken)
	if body := decode(t, rec); body["count"] != float64(0) {
		t.Fatalf("purged task still listed: %v", body)
	}
}

func TestReopenTaskAndStaleUpdate(t *testing.T) {
	h := newHandler(t)
	rec := requestJSON(t, h, http.MethodPost, "/api/v1/tasks", testToken, map[string]any{"title": "可重开"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create status = %d", rec.Code)
	}
	created := taskBody(t, rec)
	updatedAt, _ := created["updated_at"].(string)

	rec = requestJSON(t, h, http.MethodPost, "/api/v1/tasks/T001/complete", testToken, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("complete status = %d, body=%s", rec.Code, rec.Body.String())
	}
	completed := taskBody(t, rec)
	if completed["status"] != "done" || completed["completed_at"] == nil {
		t.Fatalf("unexpected completed task: %v", completed)
	}

	// The stale version must be rejected, not silently overwrite the completion.
	rec = requestJSON(t, h, http.MethodPatch, "/api/v1/tasks/T001", testToken, map[string]any{
		"title":               "可重开（改名）",
		"expected_updated_at": updatedAt,
	})
	if rec.Code != http.StatusConflict {
		t.Fatalf("stale patch status = %d, body=%s", rec.Code, rec.Body.String())
	}
	errBody, _ := decode(t, rec)["error"].(map[string]any)
	if errBody["code"] != "stale_update" {
		t.Fatalf("stale code = %v", errBody["code"])
	}

	rec = requestJSON(t, h, http.MethodPost, "/api/v1/tasks/T001/reopen", testToken, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("reopen status = %d, body=%s", rec.Code, rec.Body.String())
	}
	reopened := taskBody(t, rec)
	if reopened["status"] != "todo" || reopened["completed_at"] != nil {
		t.Fatalf("unexpected reopened task: %v", reopened)
	}

	// Reopening an already-open task is a conflict.
	rec = requestJSON(t, h, http.MethodPost, "/api/v1/tasks/T001/reopen", testToken, nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("reopen open task status = %d", rec.Code)
	}

	// A correct version still succeeds.
	rec = requestJSON(t, h, http.MethodPatch, "/api/v1/tasks/T001", testToken, map[string]any{
		"title":               "可重开（改名）",
		"expected_updated_at": reopened["updated_at"],
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("fresh patch status = %d, body=%s", rec.Code, rec.Body.String())
	}

	rec = requestJSON(t, h, http.MethodPost, "/api/v1/tasks/T001/cancel", testToken, map[string]any{"reason": "不做了"})
	if rec.Code != http.StatusOK {
		t.Fatalf("cancel status = %d", rec.Code)
	}
	rec = requestJSON(t, h, http.MethodPost, "/api/v1/tasks/T001/reopen", testToken, nil)
	if rec.Code != http.StatusOK || taskBody(t, rec)["status"] != "todo" {
		t.Fatalf("reopen cancelled status = %d body=%s", rec.Code, rec.Body.String())
	}

	rec = request(t, h, http.MethodGet, "/api/v1/logs?task=T001", testToken)
	logs, _ := decode(t, rec)["items"].([]any)
	var sawReopen bool
	for _, item := range logs {
		if m, ok := item.(map[string]any); ok && m["action"] == "reopened" {
			sawReopen = true
		}
	}
	if !sawReopen {
		t.Fatal("missing reopened audit entry")
	}
}

func TestStrictJSONAndPayloadLimit(t *testing.T) {
	h := newHandler(t)

	rec := requestJSON(t, h, http.MethodPost, "/api/v1/tasks", testToken, map[string]any{
		"title": "x",
		"nope":  1,
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown field status = %d, body=%s", rec.Code, rec.Body.String())
	}

	raw := strings.NewReader(`{"title":"x"}{"title":"y"}`)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/tasks", raw)
	req.Header.Set("Authorization", "Bearer "+testToken)
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("trailing JSON status = %d, body=%s", rec.Code, rec.Body.String())
	}

	// 1 MiB + a little, so the MaxBytesReader fires while decoding.
	big := `{"title":"` + strings.Repeat("a", (1<<20)+16) + `"}`
	req = httptest.NewRequest(http.MethodPost, "/api/v1/tasks", strings.NewReader(big))
	req.Header.Set("Authorization", "Bearer "+testToken)
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized body status = %d, body=%s", rec.Code, rec.Body.String())
	}
	errBody, _ := decode(t, rec)["error"].(map[string]any)
	if errBody["code"] != "payload_too_large" {
		t.Fatalf("oversized code = %v", errBody["code"])
	}
}
