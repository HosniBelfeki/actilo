package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadDefaultsAndEnvOverride(t *testing.T) {
	t.Setenv("ACTILO_PROVIDER", "openrouter")
	t.Setenv("ACTILO_MAX_STEPS", "15")
	t.Setenv("OPENROUTER_API_KEY", "sk-or-test")

	cfg, err := Load("")
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.Provider != ProviderOpenRouter {
		t.Fatalf("Provider = %q, want openrouter", cfg.Provider)
	}
	if cfg.MaxSteps != 15 {
		t.Fatalf("MaxSteps = %d, want 15", cfg.MaxSteps)
	}
	if cfg.APIKey != "sk-or-test" {
		t.Fatalf("APIKey mismatch")
	}
	if cfg.BaseURL != "https://openrouter.ai/api/v1" {
		t.Fatalf("BaseURL = %q", cfg.BaseURL)
	}
}

func TestSaveNeverWritesAPIKey(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "cfg.json")
	cfg := Default()
	cfg.APIKey = "super-secret-key"
	if err := cfg.Save(path); err != nil {
		t.Fatalf("Save() error = %v", err)
	}
	loaded, err := Load(path)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if loaded.APIKey != "" {
		t.Fatalf("expected APIKey not persisted on disk, got %q", loaded.APIKey)
	}
}

func TestLoadVercelAIGatewayAutoDetect(t *testing.T) {
	t.Setenv("AI_GATEWAY_API_KEY", "vck-test-gateway-key")

	cfg, err := Load("")
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.Provider != ProviderVercel {
		t.Fatalf("Provider = %q, want vercel", cfg.Provider)
	}
	if cfg.BaseURL != "https://ai-gateway.vercel.sh/v1" {
		t.Fatalf("BaseURL = %q, want https://ai-gateway.vercel.sh/v1", cfg.BaseURL)
	}
	if cfg.Model != "anthropic/claude-sonnet-4" {
		t.Fatalf("Model = %q, want anthropic/claude-sonnet-4", cfg.Model)
	}
	if cfg.APIKey != "vck-test-gateway-key" {
		t.Fatalf("APIKey mismatch")
	}
}

func TestKeyIsNeverSentToAnotherVendor(t *testing.T) {
	t.Setenv("ACTILO_PROVIDER", "anthropic")
	t.Setenv("OPENAI_API_KEY", "openai-test-key")
	t.Setenv("ANTHROPIC_API_KEY", "anthropic-test-key")
	cfg, err := Load("")
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.APIKey != "anthropic-test-key" {
		t.Fatalf("anthropic provider must use the anthropic key")
	}
}

func TestModeValidation(t *testing.T) {
	t.Setenv("ACTILO_MODE", "dry-run")
	cfg, err := Load("")
	if err != nil || cfg.Mode != "dry-run" {
		t.Fatalf("mode = %q err = %v", cfg.Mode, err)
	}
	t.Setenv("ACTILO_MODE", "warp")
	if _, err := Load(""); err == nil {
		t.Fatal("unknown mode must fail validation")
	}
}

func TestLegacyEnvPrefixStillWorks(t *testing.T) {
	t.Setenv("GODIVE_MODEL", "legacy/model")
	t.Setenv("ACTILO_MODEL", "")
	ApplyLegacyEnv()
	if got := os.Getenv("ACTILO_MODEL"); got != "legacy/model" {
		t.Fatalf("ACTILO_MODEL = %q, want the GODIVE_MODEL value", got)
	}
	t.Setenv("GODIVE_MODE", "guide")
	t.Setenv("ACTILO_MODE", "drive")
	ApplyLegacyEnv()
	if got := os.Getenv("ACTILO_MODE"); got != "drive" {
		t.Fatalf("an explicit ACTILO_MODE must win, got %q", got)
	}
}
