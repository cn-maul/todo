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

// Public is the API-facing view of the settings. The key is never returned.
type Public struct {
	Endpoint string `json:"endpoint"`
	Model    string `json:"model"`
	Protocol string `json:"protocol"`
	HasKey   bool   `json:"has_key"`
}

// SaveInput is the input for Save. An empty APIKey keeps the stored one.
// Protocol: "" or "auto" probes the endpoint; otherwise one of
// "openai-chat", "openai-responses", "anthropic" (skips probing — use when
// auto-detection picks the wrong protocol and chat fails with 401/404).
type SaveInput struct {
	Endpoint string
	Model    string
	APIKey   string
	Protocol string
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
		Endpoint: row.Endpoint, Model: row.Model, Protocol: row.Protocol, HasKey: row.APIKey != "",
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
	if utf8.RuneCountInString(key) > maxAPIKeyLen {
		return Public{}, &ValidationError{Field: "api_key", Message: "api_key is too long"}
	}

	protocol := ""
	switch in.Protocol {
	case "", "auto":
		probeOpts := []rosetta.Option{rosetta.WithEndpoint(endpoint)}
		if key != "" {
			probeOpts = append(probeOpts, rosetta.WithAPIKey(key))
		} else {
			// rosetta requires a non-empty key; key-less endpoints (local
			// Ollama etc.) get a placeholder.
			probeOpts = append(probeOpts, rosetta.WithAPIKey("-"))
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
	return Public{Endpoint: endpoint, Model: model, Protocol: protocol, HasKey: key != ""}, nil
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
	return v, nil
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

// sanitize strips anything that looks like an API key from upstream errors.
func sanitize(msg string) string {
	msg = strings.TrimSpace(msg)
	if len(msg) > 300 {
		msg = msg[:300]
	}
	return msg
}
