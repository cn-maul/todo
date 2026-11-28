package settings

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/cn-maul/todo/internal/config"
	"github.com/cn-maul/todo/internal/secret"
	"github.com/cn-maul/todo/internal/store"
)

func newTestService(t *testing.T, cfg config.Config) (*Service, *sql.DB) {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := store.Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	keyring, err := secret.New([]byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatalf("keyring: %v", err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	return NewService(db, keyring, cfg, logger), db
}

func TestSaveMasksKeyAndDatabaseWins(t *testing.T) {
	ctx := context.Background()
	cfg := config.Config{
		AllowHTTPLLM: true,
		BootstrapLLM: config.LLMBootstrap{
			Endpoint: "https://127.0.0.1:8443/v1",
			APIKey:   "env-key-9999",
			Model:    "env-model",
			Protocol: "openai-chat",
		},
	}
	svc, db := newTestService(t, cfg)
	key := "sk-test-secret-1234"

	saved, err := svc.Save(ctx, SaveInput{
		Provider: "test",
		Endpoint: "https://127.0.0.1:8443/v1/",
		Model:    "model-a",
		Protocol: "openai-chat",
		APIKey:   key,
	})
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	if !saved.Configured || saved.Source != SourceDatabase || saved.APIKeyHint != "1234" {
		t.Fatalf("unexpected saved config: %+v", saved)
	}
	body, _ := json.Marshal(saved)
	if bytes.Contains(body, []byte(key)) {
		t.Fatal("public config leaked the API key")
	}

	var encrypted []byte
	if err := db.QueryRow(`SELECT api_key_enc FROM llm_settings WHERE id = 1`).Scan(&encrypted); err != nil {
		t.Fatalf("read ciphertext: %v", err)
	}
	if bytes.Contains(encrypted, []byte(key)) {
		t.Fatal("API key stored in plaintext")
	}

	resolved, err := svc.Resolve(ctx)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if resolved.Source != SourceDatabase || resolved.APIKey != key || resolved.Endpoint != "https://127.0.0.1:8443/v1" {
		t.Fatalf("unexpected resolved config: %+v", resolved)
	}

	// An empty api_key keeps the stored key.
	if _, err := svc.Save(ctx, SaveInput{
		Provider: "test",
		Endpoint: "https://127.0.0.1:8443/v1",
		Model:    "model-b",
		Protocol: "openai-chat",
	}); err != nil {
		t.Fatalf("Save without key: %v", err)
	}
	resolved, err = svc.Resolve(ctx)
	if err != nil || resolved.APIKey != key || resolved.Model != "model-b" {
		t.Fatalf("stored key not preserved: %+v err=%v", resolved, err)
	}

	if err := svc.Clear(ctx); err != nil {
		t.Fatalf("Clear: %v", err)
	}
	resolved, err = svc.Resolve(ctx)
	if err != nil {
		t.Fatalf("Resolve after Clear: %v", err)
	}
	if resolved.Source != SourceEnv || resolved.APIKey != "env-key-9999" {
		t.Fatalf("environment fallback failed: %+v", resolved)
	}
	pub, err := svc.Public(ctx)
	if err != nil || pub.Source != SourceEnv || !pub.Configured || pub.APIKeyHint != "9999" {
		t.Fatalf("unexpected env public config: %+v err=%v", pub, err)
	}

	var updated, cleared int
	if err := db.QueryRow(`SELECT COUNT(*) FROM audit_logs WHERE action = 'llm_settings_updated'`).Scan(&updated); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`SELECT COUNT(*) FROM audit_logs WHERE action = 'llm_settings_cleared'`).Scan(&cleared); err != nil {
		t.Fatal(err)
	}
	if updated != 2 || cleared != 1 {
		t.Fatalf("audit counts = updated:%d cleared:%d", updated, cleared)
	}

	// Saving the first DB config without retyping can reuse the bootstrap key.
	migrated, err := svc.Save(ctx, SaveInput{
		Endpoint: "https://127.0.0.1:8443/v1",
		Model:    "env-copied",
		Protocol: "openai-chat",
	})
	if err != nil {
		t.Fatalf("Save using env key: %v", err)
	}
	if migrated.APIKeyHint != "9999" || migrated.Source != SourceDatabase {
		t.Fatalf("env key not adopted: %+v", migrated)
	}
}

func TestMasterKeyFilePreservesRawBytes(t *testing.T) {
	dir := t.TempDir()
	// 32 raw bytes whose final byte is a newline: trimming would corrupt it.
	raw := []byte("0123456789abcdef0123456789abcde\n")
	if len(raw) != secret.KeyBytes {
		t.Fatalf("test key is %d bytes", len(raw))
	}
	if err := os.WriteFile(secret.Path(dir), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	ring, err := secret.LoadOrCreate(dir, "")
	if err != nil {
		t.Fatalf("LoadOrCreate raw: %v", err)
	}
	blob, err := ring.Encrypt([]byte("hello"))
	if err != nil {
		t.Fatal(err)
	}
	plain, err := ring.Decrypt(blob)
	if err != nil || string(plain) != "hello" {
		t.Fatalf("round trip: %q err=%v", plain, err)
	}
}

func TestMasterKeyFileAcceptsEditorNewline(t *testing.T) {
	dir := t.TempDir()
	key := []byte("0123456789abcdef0123456789abcdef")
	if err := os.WriteFile(secret.Path(dir), append(append([]byte{}, key...), '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := secret.LoadOrCreate(dir, ""); err != nil {
		t.Fatalf("LoadOrCreate with trailing newline: %v", err)
	}
}

func TestValidateEndpointRejectsUnsafeTargets(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name    string
		raw     string
		allow   bool
		wantErr bool
		want    string
	}{
		{name: "metadata ipv4", raw: "http://169.254.169.254/latest", allow: true, wantErr: true},
		{name: "metadata ipv6", raw: "https://[fd00:ec2::254]/", allow: true, wantErr: true},
		{name: "mapped metadata", raw: "https://[::ffff:169.254.169.254]/", allow: true, wantErr: true},
		{name: "http disabled", raw: "http://127.0.0.1:11434/v1", allow: false, wantErr: true},
		{name: "local ollama", raw: "http://127.0.0.1:11434/v1/", allow: true, want: "http://127.0.0.1:11434/v1"},
		{name: "private ip", raw: "https://192.168.1.20:8443/v1/", allow: true, want: "https://192.168.1.20:8443/v1"},
		{name: "ipv6 no port", raw: "https://[::1]/v1/", allow: true, want: "https://[::1]/v1"},
		{name: "ipv6 with port", raw: "https://[::1]:8443/v1", allow: true, want: "https://[::1]:8443/v1"},
		{name: "query", raw: "https://example.com/v1?key=x", allow: true, wantErr: true},
		{name: "userinfo", raw: "https://user:pass@example.com/v1", allow: true, wantErr: true},
		{name: "scheme", raw: "ftp://example.com/v1", allow: true, wantErr: true},
		{name: "unspecified", raw: "http://0.0.0.0/v1", allow: true, wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ValidateEndpoint(ctx, tc.raw, tc.allow)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got %q", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestProbeAndTestAgainstOpenAICompatibleServer(t *testing.T) {
	ctx := context.Background()
	var chatCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-key" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/models"):
			_, _ = io.WriteString(w, `{"object":"list","data":[{"id":"mock-chat","object":"model"},{"id":"mock-embed","object":"model"}]}`)
		case strings.HasSuffix(r.URL.Path, "/chat/completions"):
			chatCalls.Add(1)
			_, _ = io.WriteString(w, `{"id":"chatcmpl-1","object":"chat.completion","created":1,"model":"mock-chat","choices":[{"index":0,"message":{"role":"assistant","content":"OK"},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":1,"total_tokens":4}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	svc, _ := newTestService(t, config.Config{AllowHTTPLLM: true})
	probe, err := svc.Probe(ctx, ProbeInput{
		Endpoint: srv.URL + "/v1",
		APIKey:   "test-key",
		Force:    true,
	})
	if err != nil {
		t.Fatalf("Probe: %v", err)
	}
	if probe.Protocol != "openai-chat" || !probe.DetectedAuto {
		t.Fatalf("unexpected probe result: %+v", probe)
	}
	found := false
	for _, m := range probe.Models {
		if m.ID == "mock-chat" {
			found = true
		}
	}
	if !found {
		t.Fatalf("mock-chat missing from models: %+v", probe.Models)
	}

	result, err := svc.Test(ctx, ProbeInput{
		Endpoint: srv.URL + "/v1",
		APIKey:   "test-key",
		Model:    "mock-chat",
	})
	if err != nil {
		t.Fatalf("Test: %v", err)
	}
	if !result.OK || result.Reply != "OK" || result.Error != "" {
		t.Fatalf("unexpected test result: %+v", result)
	}
	if chatCalls.Load() != 1 {
		t.Fatalf("chat calls = %d, want 1", chatCalls.Load())
	}
}

func TestSafeHTTPClientStripsAuthOnCrossOriginRedirect(t *testing.T) {
	var seen string
	sink := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = r.Header.Get("Authorization")
		w.WriteHeader(http.StatusOK)
	}))
	defer sink.Close()
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, sink.URL, http.StatusFound)
	}))
	defer source.Close()

	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, source.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer sk-must-not-leak")
	req.Header.Set("X-Api-Key", "sk-must-not-leak")
	resp, err := newSafeHTTPClient(true).Do(req)
	if err != nil {
		t.Fatalf("redirect request: %v", err)
	}
	_ = resp.Body.Close()
	if seen != "" {
		t.Fatalf("credentials followed cross-origin redirect: %q", seen)
	}
}

func TestUsageSummary(t *testing.T) {
	ctx := context.Background()
	svc, db := newTestService(t, config.Config{})
	now := NowTimestamp()
	for _, row := range []struct {
		model      string
		prompt     int
		completion int
	}{
		{"m1", 10, 5},
		{"m1", 2, 1},
		{"m2", 7, 3},
	} {
		if _, err := db.Exec(
			`INSERT INTO llm_usage (model, protocol, prompt_tokens, completion_tokens, created_at)
			 VALUES (?, 'openai-chat', ?, ?, ?)`,
			row.model, row.prompt, row.completion, now,
		); err != nil {
			t.Fatalf("insert usage: %v", err)
		}
	}
	summary, err := svc.Usage(ctx, 30)
	if err != nil {
		t.Fatalf("Usage: %v", err)
	}
	if summary.TotalPromptTokens != 19 || summary.TotalCompletionTokens != 9 {
		t.Fatalf("unexpected totals: %+v", summary)
	}
	if len(summary.ByModel) != 2 || summary.ByModel[0].Model != "m1" {
		t.Fatalf("unexpected by_model: %+v", summary.ByModel)
	}
	if _, err := svc.Usage(ctx, 0); err == nil {
		t.Fatal("days=0 should be rejected")
	}
}

func TestChangingEndpointOriginRequiresNewKey(t *testing.T) {
	ctx := context.Background()
	svc, _ := newTestService(t, config.Config{AllowHTTPLLM: true})

	const key = "sk-origin-bound-9999"
	if _, err := svc.Save(ctx, SaveInput{
		Endpoint: "https://127.0.0.1:8443/v1",
		Model:    "model-a",
		Protocol: "openai-chat",
		APIKey:   key,
	}); err != nil {
		t.Fatalf("initial Save: %v", err)
	}

	assertKeyRequired := func(t *testing.T, err error) {
		t.Helper()
		var ve *ValidationError
		if !errors.As(err, &ve) || ve.Field != "api_key" {
			t.Fatalf("expected api_key validation error, got %v", err)
		}
	}

	// A different port is a different origin: the stored key must not travel.
	_, err := svc.Save(ctx, SaveInput{
		Endpoint: "https://127.0.0.1:9443/v1",
		Model:    "model-b",
		Protocol: "openai-chat",
	})
	assertKeyRequired(t, err)

	// Probe/Test share the same credential path.
	_, err = svc.Probe(ctx, ProbeInput{
		Endpoint: "https://127.0.0.1:9443/v1",
		Model:    "model-b",
		Protocol: "openai-chat",
		Force:    true,
	})
	assertKeyRequired(t, err)

	// Same origin, different path remains a convenience-supported change.
	if _, err := svc.Save(ctx, SaveInput{
		Endpoint: "https://127.0.0.1:8443/v2",
		Model:    "model-c",
		Protocol: "openai-chat",
	}); err != nil {
		t.Fatalf("same-origin Save without key: %v", err)
	}
}
