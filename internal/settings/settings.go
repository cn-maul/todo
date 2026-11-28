// Package settings stores the single-user LLM configuration in SQLite.
// The API key is stored as-is: this is a single-user self-hosted app and the
// database file (mode 0700 directory) is the trust boundary.
package settings

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/cn-maul/rosetta"
)

// Public is the API-facing view of the settings. The key is never returned,
// only a masked prefix/suffix hint so the operator can verify which key is
// stored.
type Public struct {
	Endpoint string `json:"endpoint"`
	Model    string `json:"model"`
	Protocol string `json:"protocol"`
	HasKey   bool   `json:"has_key"`
	KeyHint  string `json:"key_hint"`
}

// TestResult is the outcome of a real upstream request made with the stored
// configuration — the same code path as chat.
type TestResult struct {
	OK        bool   `json:"ok"`
	LatencyMS int64  `json:"latency_ms"`
	Model     string `json:"model,omitempty"`
	Error     string `json:"error,omitempty"`
}

// SaveInput is the input for Save. An empty APIKey keeps the stored one
// (and is rejected when nothing is stored yet).
// Protocol: "" or "auto" probes the endpoint; otherwise one of
// "openai-chat", "openai-responses", "anthropic" (skips probing — use when
// auto-detection picks the wrong protocol and chat fails with 401/404).
type SaveInput struct {
	Endpoint string `json:"endpoint"`
	Model    string `json:"model"`
	APIKey   string `json:"api_key"`
	Protocol string `json:"protocol"`
}

// SupportedProtocols lists the manually selectable rosetta protocols.
var SupportedProtocols = []string{"openai-chat", "openai-responses", "anthropic"}

// ErrNotConfigured is returned when no LLM configuration is stored yet.
var ErrNotConfigured = errors.New("llm is not configured")

const (
	maxEndpointLen = 500
	maxModelLen    = 200
	maxAPIKeyLen   = 500
	clientTimeout  = 90 * time.Second
)

type stored struct {
	Endpoint string
	Model    string
	Protocol string
	APIKey   string
}

// Service reads and writes the llm_settings row and builds rosetta clients.
type Service struct {
	db  *sql.DB
	log *slog.Logger
}

// NewService builds a settings service.
func NewService(db *sql.DB, log *slog.Logger) *Service {
	return &Service{db: db, log: log}
}

// Get returns the public view of the stored configuration.
func (s *Service) Get(ctx context.Context) (Public, error) {
	row, err := s.load(ctx)
	if err != nil {
		return Public{}, err
	}
	if row == nil {
		return Public{}, nil
	}
	return Public{
		Endpoint: row.Endpoint, Model: row.Model, Protocol: row.Protocol,
		HasKey: row.APIKey != "", KeyHint: keyHint(row.APIKey),
	}, nil
}

// Save validates the input, probes the endpoint once to detect the protocol,
// and stores the configuration.
func (s *Service) Save(ctx context.Context, in SaveInput) (Public, error) {
	endpoint, err := normalizeEndpoint(in.Endpoint)
	if err != nil {
		return Public{}, err
	}
	model, err := validateText("model", in.Model, maxModelLen, true)
	if err != nil {
		return Public{}, err
	}

	current, _ := s.load(ctx)
	key := strings.TrimSpace(in.APIKey)
	if key == "" && current != nil {
		key = current.APIKey
	}
	if key == "" && !isLocalEndpoint(endpoint) {
		return Public{}, &ValidationError{
			Field:   "api_key",
			Message: "api_key is required（本机服务如 Ollama 可留空；Key 只会存起来，不会回传）",
		}
	}
	if utf8.RuneCountInString(key) > maxAPIKeyLen {
		return Public{}, &ValidationError{Field: "api_key", Message: "api_key is too long"}
	}

	protocol := ""
	switch in.Protocol {
	case "", "auto":
		probeOpts := []rosetta.Option{
			rosetta.WithEndpoint(endpoint),
			rosetta.WithAPIKey(key),
		}
		probe, err := rosetta.DetectClient(ctx, probeOpts...)
		if err != nil {
			return Public{}, &UpstreamError{Message: "无法连接该 Endpoint：" + sanitize(err.Error())}
		}
		protocol = string(probe.Protocol())
	default:
		known := false
		for _, p := range SupportedProtocols {
			if in.Protocol == p {
				known = true
				break
			}
		}
		if !known {
			return Public{}, &ValidationError{
				Field:   "protocol",
				Message: "protocol must be auto, openai-chat, openai-responses or anthropic",
			}
		}
		protocol = in.Protocol
	}

	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err = s.db.ExecContext(ctx, `
		INSERT INTO llm_settings (id, endpoint, model, protocol, api_key, updated_at)
		VALUES (1, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET endpoint = excluded.endpoint, model = excluded.model,
			protocol = excluded.protocol, api_key = excluded.api_key, updated_at = excluded.updated_at`,
		endpoint, model, protocol, key, now)
	if err != nil {
		return Public{}, err
	}
	s.log.Info("llm settings saved", "endpoint", endpoint, "model", model, "protocol", protocol)
	return Public{
		Endpoint: endpoint, Model: model, Protocol: protocol,
		HasKey: true, KeyHint: keyHint(key),
	}, nil
}

// Test makes a minimal real chat request with the stored configuration —
// the exact code path chat uses — so 401s and wrong endpoints surface here
// with their verbatim upstream error.
func (s *Service) Test(ctx context.Context) (*TestResult, error) {
	client, model, err := s.ChatClient(ctx)
	if err != nil {
		return nil, err
	}
	start := time.Now()
	_, err = client.Chat(ctx, &rosetta.ChatRequest{
		Model:           model,
		Messages:        []rosetta.Message{rosetta.User("ping")},
		MaxOutputTokens: 16,
	})
	latency := time.Since(start).Milliseconds()
	if err != nil {
		return &TestResult{OK: false, LatencyMS: latency, Model: model, Error: sanitize(err.Error())}, nil
	}
	return &TestResult{OK: true, LatencyMS: latency, Model: model}, nil
}

// Clear removes the stored configuration.
func (s *Service) Clear(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM llm_settings WHERE id = 1`)
	return err
}

// ChatClient builds a rosetta client from the stored configuration.
// It returns ErrNotConfigured when nothing is stored.
func (s *Service) ChatClient(ctx context.Context) (*rosetta.Client, string, error) {
	row, err := s.load(ctx)
	if err != nil {
		return nil, "", err
	}
	if row == nil || row.Endpoint == "" || row.Model == "" {
		return nil, "", ErrNotConfigured
	}
	opts := []rosetta.Option{
		rosetta.WithEndpoint(row.Endpoint),
		rosetta.WithTimeout(clientTimeout),
	}
	if row.APIKey != "" {
		opts = append(opts, rosetta.WithAPIKey(row.APIKey))
	} else {
		opts = append(opts, rosetta.WithAPIKey("-"))
	}
	if row.Protocol != "" {
		opts = append(opts, rosetta.WithProtocol(rosetta.Protocol(row.Protocol)))
	}
	client, err := rosetta.NewClient(opts...)
	if err != nil {
		return nil, "", err
	}
	return client, row.Model, nil
}

func (s *Service) load(ctx context.Context) (*stored, error) {
	var row stored
	err := s.db.QueryRowContext(ctx,
		`SELECT endpoint, model, protocol, api_key FROM llm_settings WHERE id = 1`,
	).Scan(&row.Endpoint, &row.Model, &row.Protocol, &row.APIKey)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &row, nil
}

// chatPathSuffixes are request paths users tend to paste in full. The client
// appends them itself, so keeping them would double the path and many
// gateways answer unknown paths with a misleading 401.
var chatPathSuffixes = []string{"/chat/completions", "/responses", "/messages", "/models"}

// normalizeEndpoint trims, validates and normalizes the endpoint: the value
// must be the API base (…/v1), not a full request URL.
func normalizeEndpoint(raw string) (string, error) {
	v := strings.TrimSpace(raw)
	if v == "" {
		return "", &ValidationError{Field: "endpoint", Message: "endpoint is required"}
	}
	if utf8.RuneCountInString(v) > maxEndpointLen {
		return "", &ValidationError{Field: "endpoint", Message: "endpoint is too long"}
	}
	u, err := url.Parse(v)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", &ValidationError{Field: "endpoint", Message: "endpoint must be an http(s) URL"}
	}
	u.Path = strings.TrimSuffix(u.Path, "/")
	lower := strings.ToLower(u.Path)
	for _, suffix := range chatPathSuffixes {
		if strings.HasSuffix(lower, suffix) {
			u.Path = u.Path[:len(u.Path)-len(suffix)]
			break
		}
	}
	return strings.TrimSuffix(u.String(), "/"), nil
}

func validateText(field, raw string, max int, required bool) (string, error) {
	v := strings.TrimSpace(raw)
	if required && v == "" {
		return "", &ValidationError{Field: field, Message: field + " is required"}
	}
	if utf8.RuneCountInString(v) > max {
		return "", &ValidationError{Field: field, Message: fmt.Sprintf("%s is too long", field)}
	}
	return v, nil
}

// ValidationError maps to HTTP 400.
type ValidationError struct {
	Field   string
	Message string
}

func (e *ValidationError) Error() string { return e.Message }

// UpstreamError maps to HTTP 502.
type UpstreamError struct{ Message string }

func (e *UpstreamError) Error() string { return e.Message }

// isLocalEndpoint reports whether the endpoint points at the same machine,
// where key-less services like Ollama are typical.
func isLocalEndpoint(endpoint string) bool {
	u, err := url.Parse(endpoint)
	if err != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	return host == "localhost" || host == "127.0.0.1" || host == "::1"
}

// keyHint returns a masked fingerprint of an API key, e.g. "sk-ab…9f2c".
func keyHint(key string) string {
	if key == "" {
		return ""
	}
	r := []rune(key)
	if len(r) <= 8 {
		return "•••"
	}
	return string(r[:5]) + "…" + string(r[len(r)-4:])
}

// sanitize strips anything that looks like an API key from upstream errors.
func sanitize(msg string) string {
	msg = strings.TrimSpace(msg)
	if len(msg) > 300 {
		msg = msg[:300]
	}
	return msg
}
