package config

import (
	"log/slog"
	"testing"
	"time"
)

var allEnv = []string{
	"TODO_LISTEN", "TODO_DATA_DIR", "TODO_TOKEN", "TODO_MASTER_KEY",
	"TODO_MAX_ITERATIONS", "TODO_ALLOW_HTTP_LLM", "TODO_LOG_LEVEL",
	"TODO_RATE_LIMIT_CHAT",
	"ROSETTA_ENDPOINT", "ROSETTA_API_KEY", "ROSETTA_MODEL", "ROSETTA_PROTOCOL",
}

func clearEnv(t *testing.T) {
	t.Helper()
	for _, k := range allEnv {
		t.Setenv(k, "")
	}
}

func TestLoadDefaults(t *testing.T) {
	clearEnv(t)
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Listen != DefaultListen {
		t.Errorf("Listen = %q, want %q", cfg.Listen, DefaultListen)
	}
	if cfg.MaxIterations != DefaultMaxIter {
		t.Errorf("MaxIterations = %d, want %d", cfg.MaxIterations, DefaultMaxIter)
	}
	if cfg.LogLevel != slog.LevelInfo {
		t.Errorf("LogLevel = %v, want info", cfg.LogLevel)
	}
	if cfg.AllowHTTPLLM {
		t.Error("AllowHTTPLLM should default to false")
	}
	if cfg.DataDir == "" {
		t.Error("DataDir should be resolved to an absolute path")
	}
}

func TestLoadCustom(t *testing.T) {
	clearEnv(t)
	t.Setenv("TODO_LISTEN", "0.0.0.0:9999")
	t.Setenv("TODO_MAX_ITERATIONS", "12")
	t.Setenv("TODO_ALLOW_HTTP_LLM", "true")
	t.Setenv("TODO_LOG_LEVEL", "debug")
	t.Setenv("ROSETTA_ENDPOINT", "https://example.test/v1")
	t.Setenv("ROSETTA_API_KEY", "key")
	t.Setenv("ROSETTA_MODEL", "model")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Listen != "0.0.0.0:9999" || cfg.MaxIterations != 12 || !cfg.AllowHTTPLLM {
		t.Errorf("unexpected config: %+v", cfg)
	}
	if cfg.LogLevel != slog.LevelDebug {
		t.Errorf("LogLevel = %v, want debug", cfg.LogLevel)
	}
	if cfg.BootstrapLLM.Model != "model" {
		t.Errorf("BootstrapLLM.Model = %q", cfg.BootstrapLLM.Model)
	}
}

func TestLoadRejectsBadValues(t *testing.T) {
	cases := map[string]string{
		"TODO_LISTEN":         "not-an-address",
		"TODO_MAX_ITERATIONS": "0",
		"TODO_ALLOW_HTTP_LLM": "maybe",
		"TODO_LOG_LEVEL":      "verbose",
		"TODO_TOKEN":          "short",
	}
	for key, value := range cases {
		t.Run(key, func(t *testing.T) {
			clearEnv(t)
			t.Setenv(key, value)
			if _, err := Load(); err == nil {
				t.Fatalf("Load accepted %s=%q", key, value)
			}
		})
	}
}

func TestParseRateLimit(t *testing.T) {
	good := map[string]RateLimit{
		"10/min": {Count: 10, Per: time.Minute},
		"5/sec":  {Count: 5, Per: time.Second},
		"2/hour": {Count: 2, Per: time.Hour},
		" OFF ":  {},
		"":       {},
	}
	for spec, want := range good {
		got, err := ParseRateLimit(spec)
		if err != nil {
			t.Fatalf("ParseRateLimit(%q): %v", spec, err)
		}
		if got != want {
			t.Errorf("ParseRateLimit(%q) = %+v, want %+v", spec, got, want)
		}
	}
	for _, spec := range []string{"10", "0/min", "-1/min", "10/day", "x/min"} {
		if _, err := ParseRateLimit(spec); err == nil {
			t.Errorf("ParseRateLimit(%q) accepted an invalid spec", spec)
		}
	}
}

func TestLoadRejectsBadRateLimit(t *testing.T) {
	clearEnv(t)
	t.Setenv("TODO_RATE_LIMIT_CHAT", "10/day")
	if _, err := Load(); err == nil {
		t.Fatal("Load accepted an invalid TODO_RATE_LIMIT_CHAT")
	}
}

func TestLoadRateLimitDefault(t *testing.T) {
	clearEnv(t)
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	rl, err := ParseRateLimit(cfg.RateLimitChat)
	if err != nil || rl.Count != 10 || rl.Per != time.Minute {
		t.Fatalf("default rate limit = %+v err=%v", rl, err)
	}
}
