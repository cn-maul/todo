// Package config loads runtime configuration from the environment.
package config

import (
	"fmt"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	DefaultListen  = "127.0.0.1:8787"
	DefaultDataDir = "./data"
	MinTokenBytes  = 32
	DefaultMaxIter = 8
)

// LLMBootstrap holds the optional environment-only LLM configuration.
// Once the web settings page stores a configuration, the database wins.
type LLMBootstrap struct {
	Endpoint string
	APIKey   string
	Model    string
	Protocol string
}

// RateLimit is a simple token-bucket budget: Count requests per Per period.
// The zero value disables limiting.
type RateLimit struct {
	Count int
	Per   time.Duration
}

// Enabled reports whether the budget allows any request at all.
func (r RateLimit) Enabled() bool { return r.Count > 0 && r.Per > 0 }

// ParseRateLimit parses "N/sec", "N/min", "N/hour" (short forms accepted).
// An empty spec or "off" disables the limit and returns the zero value.
func ParseRateLimit(spec string) (RateLimit, error) {
	spec = strings.ToLower(strings.TrimSpace(spec))
	if spec == "" || spec == "off" || spec == "0" {
		return RateLimit{}, nil
	}
	countText, unit, ok := strings.Cut(spec, "/")
	if !ok {
		return RateLimit{}, fmt.Errorf("rate limit %q must look like 10/min", spec)
	}
	count, err := strconv.Atoi(strings.TrimSpace(countText))
	if err != nil || count <= 0 || count > 100000 {
		return RateLimit{}, fmt.Errorf("rate limit %q has an invalid count", spec)
	}
	var per time.Duration
	switch strings.TrimSpace(unit) {
	case "s", "sec", "second", "seconds":
		per = time.Second
	case "m", "min", "minute", "minutes":
		per = time.Minute
	case "h", "hour", "hours":
		per = time.Hour
	default:
		return RateLimit{}, fmt.Errorf("rate limit %q has an unknown unit (use sec, min or hour)", spec)
	}
	return RateLimit{Count: count, Per: per}, nil
}

// Config is the fully resolved runtime configuration.
type Config struct {
	Listen  string
	DataDir string

	// Token is the operator-provided API token. Empty means "generate/load
	// from ${DataDir}/token".
	Token        string
	MasterKeyB64 string

	MaxIterations int
	AllowHTTPLLM  bool
	RateLimitChat string
	LogLevel      slog.Level

	BootstrapLLM LLMBootstrap
}

// Load reads the environment and validates it. It does not create directories
// or files; that is the caller's job.
func Load() (Config, error) {
	cfg := Config{
		Listen:        env("TODO_LISTEN", DefaultListen),
		DataDir:       env("TODO_DATA_DIR", DefaultDataDir),
		Token:         os.Getenv("TODO_TOKEN"),
		MasterKeyB64:  os.Getenv("TODO_MASTER_KEY"),
		MaxIterations: DefaultMaxIter,
		AllowHTTPLLM:  false,
		RateLimitChat: env("TODO_RATE_LIMIT_CHAT", "10/min"),
		LogLevel:      slog.LevelInfo,
		BootstrapLLM: LLMBootstrap{
			Endpoint: os.Getenv("ROSETTA_ENDPOINT"),
			APIKey:   os.Getenv("ROSETTA_API_KEY"),
			Model:    os.Getenv("ROSETTA_MODEL"),
			Protocol: os.Getenv("ROSETTA_PROTOCOL"),
		},
	}

	if _, _, err := net.SplitHostPort(cfg.Listen); err != nil {
		return cfg, fmt.Errorf("TODO_LISTEN %q is not host:port: %w", cfg.Listen, err)
	}
	if cfg.DataDir == "" {
		return cfg, fmt.Errorf("TODO_DATA_DIR must not be empty")
	}
	abs, err := filepath.Abs(cfg.DataDir)
	if err != nil {
		return cfg, fmt.Errorf("resolve TODO_DATA_DIR: %w", err)
	}
	cfg.DataDir = abs

	if v := os.Getenv("TODO_MAX_ITERATIONS"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 64 {
			return cfg, fmt.Errorf("TODO_MAX_ITERATIONS must be an integer in [1,64], got %q", v)
		}
		cfg.MaxIterations = n
	}
	if v := os.Getenv("TODO_ALLOW_HTTP_LLM"); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			return cfg, fmt.Errorf("TODO_ALLOW_HTTP_LLM must be a boolean, got %q", v)
		}
		cfg.AllowHTTPLLM = b
	}
	if _, err := ParseRateLimit(cfg.RateLimitChat); err != nil {
		return cfg, fmt.Errorf("TODO_RATE_LIMIT_CHAT: %w", err)
	}
	if v := os.Getenv("TODO_LOG_LEVEL"); v != "" {
		level, err := parseLevel(v)
		if err != nil {
			return cfg, err
		}
		cfg.LogLevel = level
	}
	if cfg.Token != "" && len(cfg.Token) < MinTokenBytes {
		return cfg, fmt.Errorf("TODO_TOKEN must be at least %d bytes", MinTokenBytes)
	}
	return cfg, nil
}

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func parseLevel(v string) (slog.Level, error) {
	switch v {
	case "debug", "DEBUG":
		return slog.LevelDebug, nil
	case "info", "INFO":
		return slog.LevelInfo, nil
	case "warn", "WARN":
		return slog.LevelWarn, nil
	case "error", "ERROR":
		return slog.LevelError, nil
	default:
		return 0, fmt.Errorf("TODO_LOG_LEVEL must be debug|info|warn|error, got %q", v)
	}
}
