// Package settings resolves, encrypts and tests the LLM configuration.
package settings

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/cn-maul/rosetta"

	"github.com/cn-maul/todo/internal/config"
	"github.com/cn-maul/todo/internal/secret"
)

const (
	SourceDatabase = "database"
	SourceEnv      = "env"
	SourceNone     = "none"

	maxProviderRunes = 64
	maxModelRunes    = 200
	maxAPIKeyBytes   = 8192
	maxModelResults  = 500
	probeCacheTTL    = 10 * time.Minute
	probeCacheMax    = 32

	chatStreamIdleTimeout = 90 * time.Second
	chatDefaultMaxTokens  = 2048
)

// TimestampLayout is the fixed-width UTC layout used by timestamps stored in
// llm_usage. Fixed width keeps lexicographic comparison correct.
const TimestampLayout = "2006-01-02T15:04:05.000000000Z"

// ErrNotConfigured is returned when neither the database nor the environment
// provides a complete LLM configuration.
var ErrNotConfigured = errors.New("LLM is not configured")

// ErrStoredKeyUnavailable means the stored key cannot be decrypted with the
// current master key. The configuration must be cleared or its key re-entered.
var ErrStoredKeyUnavailable = errors.New("stored LLM API key cannot be decrypted")

// ValidationError reports an invalid client-supplied setting.
type ValidationError struct {
	Field   string
	Message string
}

func (e *ValidationError) Error() string { return e.Message }

// UpstreamError reports a failed LLM probe. Its message is already sanitized.
type UpstreamError struct{ Message string }

func (e *UpstreamError) Error() string { return e.Message }

// PublicConfig is safe to return to clients: it never contains the key.
type PublicConfig struct {
	Provider   string `json:"provider"`
	Endpoint   string `json:"endpoint"`
	Model      string `json:"model"`
	Protocol   string `json:"protocol"`
	APIKeySet  bool   `json:"api_key_set"`
	APIKeyHint string `json:"api_key_hint"`
	Source     string `json:"source"`
	Configured bool   `json:"configured"`
	UpdatedAt  string `json:"updated_at,omitempty"`
}

// Resolved is the internal configuration, including the decrypted key.
// Callers must never serialize it.
type Resolved struct {
	Provider string
	Endpoint string
	Model    string
	Protocol string
	APIKey   string
	Source   string
}

// Model is one entry from a provider /models response.
type Model struct {
	ID            string `json:"id"`
	DisplayName   string `json:"display_name,omitempty"`
	Type          string `json:"type,omitempty"`
	ContextWindow int    `json:"context_window,omitempty"`
}

// ProbeResult is returned by Probe.
type ProbeResult struct {
	Protocol     string  `json:"protocol"`
	DetectedAuto bool    `json:"detected_auto"`
	Models       []Model `json:"models"`
	Warning      string  `json:"warning,omitempty"`
}

// TestResult is returned by Test; upstream failures are reported in Error
// with OK=false rather than as a transport error.
type TestResult struct {
	OK        bool   `json:"ok"`
	LatencyMS int64  `json:"latency_ms"`
	Protocol  string `json:"protocol"`
	Model     string `json:"model"`
	Reply     string `json:"reply,omitempty"`
	Error     string `json:"error,omitempty"`
}

// ModelUsage reports token usage for one model.
type ModelUsage struct {
	Model            string `json:"model"`
	PromptTokens     int64  `json:"prompt_tokens"`
	CompletionTokens int64  `json:"completion_tokens"`
}

// UsageSummary reports token usage over a window.
type UsageSummary struct {
	Days                  int          `json:"days"`
	TotalPromptTokens     int64        `json:"total_prompt_tokens"`
	TotalCompletionTokens int64        `json:"total_completion_tokens"`
	ByModel               []ModelUsage `json:"by_model"`
}

// SaveInput is a validated settings update.
type SaveInput struct {
	Provider string
	Endpoint string
	Model    string
	Protocol string
	APIKey   string
}

// ProbeInput may override any saved value; empty fields fall back to the
// current configuration.
type ProbeInput struct {
	Endpoint string
	APIKey   string
	Protocol string
	Model    string
	Force    bool
}

// Service owns LLM settings and probing.
type Service struct {
	db         *sql.DB
	keyring    *secret.Keyring
	cfg        config.Config
	log        *slog.Logger
	httpClient *http.Client

	cacheMu sync.Mutex
	cache   map[string]cachedProbe
}

type stored struct {
	provider  string
	endpoint  string
	model     string
	protocol  string
	encrypted []byte
	hint      string
	updatedAt string
}

type cachedProbe struct {
	result  ProbeResult
	expires time.Time
}

// NewService builds the settings service.
func NewService(db *sql.DB, keyring *secret.Keyring, cfg config.Config, log *slog.Logger) *Service {
	if log == nil {
		log = slog.Default()
	}
	return &Service{
		db:         db,
		keyring:    keyring,
		cfg:        cfg,
		log:        log,
		httpClient: newSafeHTTPClient(cfg.AllowHTTPLLM),
		cache:      make(map[string]cachedProbe),
	}
}

// Public returns the effective configuration with the key masked.
func (s *Service) Public(ctx context.Context) (PublicConfig, error) {
	st, err := s.loadStored(ctx)
	if err != nil {
		return PublicConfig{Source: SourceDatabase}, err
	}
	if st != nil {
		key, derr := s.keyring.Decrypt(st.encrypted)
		out := PublicConfig{
			Provider:   st.provider,
			Endpoint:   st.endpoint,
			Model:      st.model,
			Protocol:   st.protocol,
			APIKeySet:  true,
			APIKeyHint: st.hint,
			Source:     SourceDatabase,
			UpdatedAt:  st.updatedAt,
		}
		if derr != nil {
			return out, fmt.Errorf("%w: %v", ErrStoredKeyUnavailable, derr)
		}
		out.APIKeySet = len(key) > 0
		out.Configured = out.Endpoint != "" && out.Model != "" && out.APIKeySet
		return out, nil
	}

	b := s.cfg.BootstrapLLM
	source := SourceNone
	if b.Endpoint != "" || b.APIKey != "" || b.Model != "" {
		source = SourceEnv
	}
	out := PublicConfig{
		Endpoint:  b.Endpoint,
		Model:     b.Model,
		Protocol:  b.Protocol,
		APIKeySet: b.APIKey != "",
		Source:    source,
	}
	if b.APIKey != "" {
		out.APIKeyHint = keyHint(b.APIKey)
	}
	out.Configured = source == SourceEnv && b.Endpoint != "" && b.APIKey != "" && b.Model != ""
	return out, nil
}

// Resolve returns the effective configuration with the decrypted key.
func (s *Service) Resolve(ctx context.Context) (*Resolved, error) {
	st, err := s.loadStored(ctx)
	if err != nil {
		return nil, err
	}
	if st != nil {
		key, err := s.keyring.Decrypt(st.encrypted)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrStoredKeyUnavailable, err)
		}
		r := &Resolved{
			Provider: st.provider,
			Endpoint: st.endpoint,
			Model:    st.model,
			Protocol: st.protocol,
			APIKey:   string(key),
			Source:   SourceDatabase,
		}
		if r.Endpoint == "" || r.Model == "" || r.APIKey == "" {
			return nil, ErrNotConfigured
		}
		return r, nil
	}

	b := s.cfg.BootstrapLLM
	r := &Resolved{
		Endpoint: b.Endpoint,
		Model:    b.Model,
		Protocol: b.Protocol,
		APIKey:   b.APIKey,
		Source:   SourceEnv,
	}
	if r.Endpoint == "" || r.Model == "" || r.APIKey == "" {
		return nil, ErrNotConfigured
	}
	return r, nil
}

// ChatClient resolves the current configuration and returns a client ready
// for streaming chat. When the protocol is pinned the client is built
// directly; otherwise rosetta probes the endpoint once. Transport and
// discovery failures are returned as UpstreamError with a redacted message.
func (s *Service) ChatClient(ctx context.Context) (*rosetta.Client, *Resolved, error) {
	r, err := s.Resolve(ctx)
	if err != nil {
		return nil, nil, err
	}
	endpoint, err := ValidateEndpoint(ctx, r.Endpoint, s.cfg.AllowHTTPLLM)
	if err != nil {
		return nil, nil, err
	}
	r.Endpoint = endpoint

	opts := []rosetta.Option{
		rosetta.WithEndpoint(endpoint),
		rosetta.WithAPIKey(r.APIKey),
		rosetta.WithHTTPClient(s.httpClient),
		rosetta.WithStreamIdleTimeout(chatStreamIdleTimeout),
		rosetta.WithDefaultMaxOutputTokens(chatDefaultMaxTokens),
		rosetta.WithTimeout(30 * time.Second),
	}

	var client *rosetta.Client
	if r.Protocol != "" {
		opts = append(opts, rosetta.WithProtocol(rosetta.Protocol(r.Protocol)))
		client, err = rosetta.NewClient(opts...)
	} else {
		client, err = rosetta.DetectClient(ctx, opts...)
	}
	if err != nil {
		return nil, nil, &UpstreamError{Message: sanitizeError(err, endpoint, r.APIKey)}
	}
	if r.Protocol == "" {
		r.Protocol = string(client.Protocol())
	}
	return client, r, nil
}

// Save validates, encrypts and stores the configuration.
func (s *Service) Save(ctx context.Context, in SaveInput) (PublicConfig, error) {
	endpoint, err := ValidateEndpoint(ctx, in.Endpoint, s.cfg.AllowHTTPLLM)
	if err != nil {
		return PublicConfig{}, err
	}
	model, err := validText("model", in.Model, maxModelRunes, true)
	if err != nil {
		return PublicConfig{}, err
	}
	provider, err := validText("provider", in.Provider, maxProviderRunes, false)
	if err != nil {
		return PublicConfig{}, err
	}
	if provider == "" {
		provider = "custom"
	}
	protocol, err := normalizeProtocol(in.Protocol)
	if err != nil {
		return PublicConfig{}, err
	}

	st, err := s.loadStored(ctx)
	if err != nil {
		return PublicConfig{}, err
	}
	key := strings.TrimSpace(in.APIKey)
	if key == "" {
		currentEndpoint := ""
		if st == nil {
			// Saving from the first-run wizard may keep the bootstrap key:
			// an empty api_key means "keep the effective key", including the
			// one currently supplied by the environment.
			key = strings.TrimSpace(s.cfg.BootstrapLLM.APIKey)
			currentEndpoint = s.cfg.BootstrapLLM.Endpoint
			if key == "" {
				return PublicConfig{}, &ValidationError{Field: "api_key", Message: "api_key is required"}
			}
		} else {
			existing, derr := s.keyring.Decrypt(st.encrypted)
			if derr != nil {
				return PublicConfig{}, fmt.Errorf("%w: %v", ErrStoredKeyUnavailable, derr)
			}
			key = string(existing)
			currentEndpoint = st.endpoint
		}
		if currentEndpoint != "" && !sameEndpointOrigin(endpoint, currentEndpoint) {
			return PublicConfig{}, &ValidationError{
				Field:   "api_key",
				Message: "api_key is required when changing the endpoint origin",
			}
		}
	}
	if err := validateAPIKey(key); err != nil {
		return PublicConfig{}, err
	}
	encrypted, err := s.keyring.Encrypt([]byte(key))
	if err != nil {
		return PublicConfig{}, fmt.Errorf("encrypt API key: %w", err)
	}
	hint := keyHint(key)
	now := NowTimestamp()

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return PublicConfig{}, err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx,
		`INSERT INTO llm_settings
		     (id, provider, endpoint, model, protocol, api_key_enc, api_key_hint, updated_at)
		 VALUES (1, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(id) DO UPDATE SET
		     provider = excluded.provider,
		     endpoint = excluded.endpoint,
		     model = excluded.model,
		     protocol = excluded.protocol,
		     api_key_enc = excluded.api_key_enc,
		     api_key_hint = excluded.api_key_hint,
		     updated_at = excluded.updated_at`,
		provider, endpoint, model, protocol, encrypted, hint, now,
	); err != nil {
		return PublicConfig{}, err
	}
	if err := writeAudit(ctx, tx, "llm_settings_updated",
		fmt.Sprintf("更新 LLM 配置：%s / %s", provider, model), now); err != nil {
		return PublicConfig{}, err
	}
	if err := tx.Commit(); err != nil {
		return PublicConfig{}, err
	}
	s.clearCache()

	return PublicConfig{
		Provider:   provider,
		Endpoint:   endpoint,
		Model:      model,
		Protocol:   protocol,
		APIKeySet:  true,
		APIKeyHint: hint,
		Source:     SourceDatabase,
		Configured: true,
		UpdatedAt:  now,
	}, nil
}

// Clear removes the database configuration, falling back to environment
// variables.
func (s *Service) Clear(ctx context.Context) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `DELETE FROM llm_settings WHERE id = 1`); err != nil {
		return err
	}
	if err := writeAudit(ctx, tx, "llm_settings_cleared", "清除 LLM 配置", NowTimestamp()); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.clearCache()
	return nil
}

// RecordAudit writes a settings-level audit entry (no task).
func (s *Service) RecordAudit(ctx context.Context, action, detail string) error {
	return writeAudit(ctx, s.db, action, detail, NowTimestamp())
}

// Probe detects the protocol and lists models.
func (s *Service) Probe(ctx context.Context, in ProbeInput) (*ProbeResult, error) {
	endpoint, key, protocol, err := s.credentials(ctx, in)
	if err != nil {
		return nil, err
	}
	cacheKey := probeCacheKey(endpoint, key, protocol)
	if !in.Force {
		if cached, ok := s.loadCache(cacheKey); ok {
			return &cached, nil
		}
	}

	proto, client, err := s.detectClient(ctx, endpoint, key, protocol)
	if err != nil {
		return nil, &UpstreamError{Message: sanitizeError(err, endpoint, key)}
	}
	result := &ProbeResult{
		Protocol:     string(proto),
		DetectedAuto: protocol == "",
		Models:       []Model{},
	}

	infos, err := client.ListModels(ctx)
	if err != nil {
		result.Warning = "models_unavailable: " + sanitizeError(err, endpoint, key)
	} else {
		seen := make(map[string]struct{}, len(infos))
		for _, info := range infos {
			if info.ID == "" || (info.Type != "" && info.Type != rosetta.ModelTypeChat) {
				continue
			}
			if _, dup := seen[info.ID]; dup {
				continue
			}
			seen[info.ID] = struct{}{}
			result.Models = append(result.Models, Model{
				ID:            info.ID,
				DisplayName:   info.DisplayName,
				Type:          info.Type,
				ContextWindow: info.ContextWindow,
			})
		}
		sort.Slice(result.Models, func(i, j int) bool {
			return strings.ToLower(result.Models[i].ID) < strings.ToLower(result.Models[j].ID)
		})
		if len(result.Models) > maxModelResults {
			result.Models = result.Models[:maxModelResults]
			result.Warning = fmt.Sprintf("only the first %d models are shown", maxModelResults)
		}
	}
	s.storeCache(cacheKey, *result)
	return result, nil
}

// Test sends one small chat request. Upstream failures are reported in the
// result, not as a returned error.
func (s *Service) Test(ctx context.Context, in ProbeInput) (*TestResult, error) {
	endpoint, key, protocol, err := s.credentials(ctx, in)
	if err != nil {
		return nil, err
	}
	model, err := validText("model", in.Model, maxModelRunes, false)
	if err != nil {
		return nil, err
	}
	if model == "" {
		if cur, rerr := s.Resolve(ctx); rerr == nil {
			model = cur.Model
		}
	}
	if model == "" {
		return nil, &ValidationError{Field: "model", Message: "model is required"}
	}

	start := time.Now()
	result := &TestResult{Model: model}
	proto, client, err := s.detectClient(ctx, endpoint, key, protocol)
	if err != nil {
		result.LatencyMS = time.Since(start).Milliseconds()
		result.Protocol = protocol
		result.Error = sanitizeError(err, endpoint, key)
		return result, nil
	}
	result.Protocol = string(proto)

	resp, err := client.Chat(ctx, &rosetta.ChatRequest{
		Model:           model,
		Messages:        []rosetta.Message{rosetta.User("Reply with OK.")},
		MaxOutputTokens: 32,
	})
	result.LatencyMS = time.Since(start).Milliseconds()
	if err != nil {
		result.Error = sanitizeError(err, endpoint, key)
		return result, nil
	}
	result.OK = true
	result.Reply = truncateRunes(strings.TrimSpace(resp.Text()), 200)
	return result, nil
}

// Usage summarizes llm_usage for the last days days.
func (s *Service) Usage(ctx context.Context, days int) (*UsageSummary, error) {
	if days < 1 || days > 365 {
		return nil, &ValidationError{Field: "days", Message: "days must be between 1 and 365"}
	}
	cutoff := time.Now().UTC().AddDate(0, 0, -days).Format(TimestampLayout)
	rows, err := s.db.QueryContext(ctx,
		`SELECT model, SUM(prompt_tokens), SUM(completion_tokens)
		 FROM llm_usage
		 WHERE created_at >= ?
		 GROUP BY model
		 ORDER BY SUM(prompt_tokens + completion_tokens) DESC, model ASC`,
		cutoff,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := &UsageSummary{Days: days, ByModel: []ModelUsage{}}
	for rows.Next() {
		var m ModelUsage
		if err := rows.Scan(&m.Model, &m.PromptTokens, &m.CompletionTokens); err != nil {
			return nil, err
		}
		out.ByModel = append(out.ByModel, m)
		out.TotalPromptTokens += m.PromptTokens
		out.TotalCompletionTokens += m.CompletionTokens
	}
	return out, rows.Err()
}

func (s *Service) credentials(ctx context.Context, in ProbeInput) (endpoint, key, protocol string, err error) {
	endpoint = strings.TrimSpace(in.Endpoint)
	key = strings.TrimSpace(in.APIKey)
	protocol, err = normalizeProtocol(in.Protocol)
	if err != nil {
		return "", "", "", err
	}

	if endpoint == "" || key == "" {
		cur, rerr := s.Resolve(ctx)
		if rerr != nil && !errors.Is(rerr, ErrNotConfigured) {
			return "", "", "", rerr
		}
		if rerr == nil {
			if endpoint == "" {
				endpoint = cur.Endpoint
			} else if key == "" && !sameEndpointOrigin(endpoint, cur.Endpoint) {
				return "", "", "", &ValidationError{
					Field:   "api_key",
					Message: "api_key is required when changing the endpoint origin",
				}
			}
			if key == "" {
				key = cur.APIKey
			}
		}
	}
	if endpoint == "" {
		return "", "", "", &ValidationError{Field: "endpoint", Message: "endpoint is required"}
	}
	if key == "" {
		return "", "", "", &ValidationError{Field: "api_key", Message: "api_key is required"}
	}
	endpoint, err = ValidateEndpoint(ctx, endpoint, s.cfg.AllowHTTPLLM)
	if err != nil {
		return "", "", "", err
	}
	return endpoint, key, protocol, nil
}

func (s *Service) detectClient(ctx context.Context, endpoint, key, protocol string) (rosetta.Protocol, *rosetta.Client, error) {
	opts := []rosetta.Option{
		rosetta.WithEndpoint(endpoint),
		rosetta.WithAPIKey(key),
		rosetta.WithHTTPClient(s.httpClient),
		rosetta.WithTimeout(30 * time.Second),
		rosetta.WithDefaultMaxOutputTokens(256),
	}
	if protocol != "" {
		opts = append(opts, rosetta.WithProtocol(rosetta.Protocol(protocol)))
	}
	client, err := rosetta.DetectClient(ctx, opts...)
	if err != nil {
		return "", nil, err
	}
	return client.Protocol(), client, nil
}

func sameEndpointOrigin(a, b string) bool {
	au, err := url.Parse(a)
	if err != nil || au.Scheme == "" || au.Host == "" {
		return false
	}
	bu, err := url.Parse(b)
	if err != nil || bu.Scheme == "" || bu.Host == "" {
		return false
	}
	return strings.EqualFold(au.Scheme, bu.Scheme) && strings.EqualFold(au.Host, bu.Host)
}

func normalizeProtocol(raw string) (string, error) {
	p := strings.ToLower(strings.TrimSpace(raw))
	switch rosetta.Protocol(p) {
	case "", rosetta.ProtoOpenAIChat, rosetta.ProtoOpenAIResponses, rosetta.ProtoAnthropic:
		return p, nil
	default:
		return "", &ValidationError{
			Field:   "protocol",
			Message: "protocol must be empty, openai-chat, openai-responses or anthropic",
		}
	}
}

func validateAPIKey(key string) error {
	if key == "" {
		return &ValidationError{Field: "api_key", Message: "api_key is required"}
	}
	if len(key) > maxAPIKeyBytes {
		return &ValidationError{Field: "api_key", Message: fmt.Sprintf("api_key must be at most %d bytes", maxAPIKeyBytes)}
	}
	for _, r := range key {
		if r < 0x20 || r == 0x7f {
			return &ValidationError{Field: "api_key", Message: "api_key must not contain control characters"}
		}
	}
	return nil
}

func validText(field, raw string, maxRunes int, required bool) (string, error) {
	v := strings.TrimSpace(raw)
	if required && v == "" {
		return "", &ValidationError{Field: field, Message: field + " is required"}
	}
	if utf8.RuneCountInString(v) > maxRunes {
		return "", &ValidationError{Field: field, Message: fmt.Sprintf("%s must be at most %d characters", field, maxRunes)}
	}
	for _, r := range v {
		if r < 0x20 || r == 0x7f {
			return "", &ValidationError{Field: field, Message: field + " must not contain control characters"}
		}
	}
	return v, nil
}

func keyHint(key string) string {
	runes := []rune(key)
	if len(runes) < 4 {
		return ""
	}
	return string(runes[len(runes)-4:])
}

// NowTimestamp returns the current UTC time in TimestampLayout.
func NowTimestamp() string { return time.Now().UTC().Format(TimestampLayout) }

func probeCacheKey(endpoint, key, protocol string) string {
	sum := sha256.Sum256([]byte(key))
	return endpoint + "\x00" + protocol + "\x00" + hex.EncodeToString(sum[:])
}

func (s *Service) loadCache(key string) (ProbeResult, bool) {
	s.cacheMu.Lock()
	defer s.cacheMu.Unlock()
	entry, ok := s.cache[key]
	if !ok {
		return ProbeResult{}, false
	}
	if time.Now().After(entry.expires) {
		delete(s.cache, key)
		return ProbeResult{}, false
	}
	return entry.result, true
}

func (s *Service) storeCache(key string, result ProbeResult) {
	s.cacheMu.Lock()
	defer s.cacheMu.Unlock()
	now := time.Now()
	if len(s.cache) >= probeCacheMax {
		for k, entry := range s.cache {
			if now.After(entry.expires) {
				delete(s.cache, k)
			}
		}
		if len(s.cache) >= probeCacheMax {
			s.cache = make(map[string]cachedProbe)
		}
	}
	s.cache[key] = cachedProbe{result: result, expires: now.Add(probeCacheTTL)}
}

func (s *Service) clearCache() {
	s.cacheMu.Lock()
	s.cache = make(map[string]cachedProbe)
	s.cacheMu.Unlock()
}

func (s *Service) loadStored(ctx context.Context) (*stored, error) {
	var st stored
	err := s.db.QueryRowContext(ctx,
		`SELECT provider, endpoint, model, protocol, api_key_enc, api_key_hint, updated_at
		 FROM llm_settings WHERE id = 1`,
	).Scan(&st.provider, &st.endpoint, &st.model, &st.protocol, &st.encrypted, &st.hint, &st.updatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &st, nil
}

type auditWriter interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

func writeAudit(ctx context.Context, q auditWriter, action, detail, at string) error {
	runes := []rune(detail)
	if len(runes) > 500 {
		detail = string(runes[:500])
	}
	_, err := q.ExecContext(ctx,
		`INSERT INTO audit_logs (task_id, action, detail, actor, created_at) VALUES (NULL, ?, ?, 'user', ?)`,
		action, detail, at,
	)
	return err
}

func sanitizeError(err error, endpoint, key string) string {
	if err == nil {
		return ""
	}
	msg := err.Error()
	var api *rosetta.APIError
	if errors.As(err, &api) {
		msg = fmt.Sprintf("HTTP %d", api.StatusCode)
		if api.Message != "" {
			msg += ": " + api.Message
		}
	}
	if endpoint != "" {
		msg = strings.ReplaceAll(msg, endpoint, "[endpoint]")
		msg = strings.ReplaceAll(msg, endpoint+"/", "[endpoint]/")
	}
	if key != "" {
		msg = strings.ReplaceAll(msg, key, "[redacted]")
	}
	msg = strings.ReplaceAll(msg, "\n", " ")
	return truncateRunes(msg, 500)
}

func truncateRunes(v string, max int) string {
	runes := []rune(v)
	if len(runes) <= max {
		return v
	}
	return string(runes[:max])
}
