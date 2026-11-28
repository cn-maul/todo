// Package config loads runtime configuration from the environment.
package config

import (
	"fmt"
	"log/slog"
	"net"
	"os"
	"path/filepath"
)

const (
	DefaultListen  = "127.0.0.1:8787"
	DefaultDataDir = "./data"
	MinTokenBytes  = 32
	DefaultMaxIter = 8
)

// Config is the fully resolved runtime configuration.
type Config struct {
	Listen  string
	DataDir string

	// Token is the operator-provided API token. Empty means "generate/load
	// from ${DataDir}/token".
	Token string

	MaxIterations int
	LogLevel      slog.Level
}

// Load reads the environment and validates it. It does not create directories
// or files; that is the caller's job.
func Load() (Config, error) {
	cfg := Config{
		Listen:        env("TODO_LISTEN", DefaultListen),
		DataDir:       env("TODO_DATA_DIR", DefaultDataDir),
		Token:         os.Getenv("TODO_TOKEN"),
		MaxIterations: DefaultMaxIter,
		LogLevel:      slog.LevelInfo,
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

	if cfg.Token != "" && len(cfg.Token) < MinTokenBytes {
		return cfg, fmt.Errorf("TODO_TOKEN must be at least %d bytes", MinTokenBytes)
	}
	if v := os.Getenv("TODO_LOG_LEVEL"); v != "" {
		level, err := parseLevel(v)
		if err != nil {
			return cfg, err
		}
		cfg.LogLevel = level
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
