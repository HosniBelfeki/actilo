package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestMain keeps the tests away from the settings of the person running them:
// Load reads ~/.actilo/.env, which holds real keys on a computer with Actilo.
func TestMain(m *testing.M) {
	os.Exit(runIsolated(m))
}

func runIsolated(m *testing.M) int {
	home, err := os.MkdirTemp("", "actilo-config-test-")
	if err != nil {
		fmt.Fprintln(os.Stderr, "create a test home:", err)
		return 1
	}
	defer os.RemoveAll(home)
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(k, "ACTILO_") || strings.HasSuffix(k, "_API_KEY") {
			_ = os.Unsetenv(k)
		}
	}
	if err := os.Setenv("ACTILO_HOME", home); err != nil {
		fmt.Fprintln(os.Stderr, "set ACTILO_HOME:", err)
		return 1
	}
	return m.Run()
}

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
		t.Fatal("the API key was written to disk") // never print the value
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
	if cfg.Model != "anthropic/claude-sonnet-5.6" {
		t.Fatalf("Model = %q, want anthropic/claude-sonnet-5.6", cfg.Model)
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

func TestEnsureUserEnv(t *testing.T) {
	t.Setenv("ACTILO_HOME", t.TempDir())
	path, err := EnsureUserEnv()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(data), "# OPENAI_API_KEY=") {
		t.Fatalf("template not written: %v %q", err, data)
	}
	for _, k := range []string{"ACTILO_TTS_URL", "ACTILO_TTS_VOICE", "ACTILO_STT_URL", "ACTILO_STT_MODEL", "ACTILO_STT_API_KEY"} {
		if !strings.Contains(string(data), "\n# "+k+"=") {
			t.Errorf("the settings template does not mention %s", k)
		}
	}
	if err := os.WriteFile(path, []byte("OPENAI_API_KEY=x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := EnsureUserEnv(); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(path); string(data) != "OPENAI_API_KEY=x\n" {
		t.Error("an existing settings file was overwritten")
	}
}

func TestDefaultListenAddrIsLoopback(t *testing.T) {
	if addr := Default().ListenAddr; ListensBeyondLoopback(addr) {
		t.Fatalf("default listen address %q is reachable from the network", addr)
	}
	for addr, want := range map[string]bool{
		"127.0.0.1:8080": false, "localhost:8080": false, "[::1]:8080": false,
		":8080": true, "0.0.0.0:8080": true, "[::]:8080": true, "192.0.2.10:8080": true,
	} {
		if got := ListensBeyondLoopback(addr); got != want {
			t.Errorf("ListensBeyondLoopback(%q) = %v, want %v", addr, got, want)
		}
	}
}

// A model given with --model must not be replaced by the provider's default.
func TestChosenModelIsKept(t *testing.T) {
	for _, p := range []ProviderKind{ProviderAnthropic, ProviderOpenRouter, ProviderGemini, ProviderVercel, ProviderOllama} {
		cfg := Default()
		cfg.Provider, cfg.Model = p, "my-model"
		cfg.Finalize()
		if cfg.Model != "my-model" {
			t.Errorf("%s: model = %q", p, cfg.Model)
		}
		cfg = Default()
		cfg.Provider = p
		cfg.Finalize()
		base, model := ProviderDefaults(p)
		if cfg.Model != model || cfg.BaseURL != base {
			t.Errorf("%s: defaults = %q %q", p, cfg.BaseURL, cfg.Model)
		}
	}
}
