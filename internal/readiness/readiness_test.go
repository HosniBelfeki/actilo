package readiness

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/HosniBelfeki/actilo/pkg/config"
)

func TestMissingKeyIsAnError(t *testing.T) {
	cfg := config.Default()
	cfg.Provider = config.ProviderAnthropic
	cfg.Driver = config.DriverMock
	cfg.APIKey = ""
	r := Run(context.Background(), cfg, Options{Version: "test"})
	if r.Ready() || r.Problems == 0 {
		t.Fatalf("expected a problem, got %+v", r.Checks)
	}
	if !strings.Contains(Text(r), "ANTHROPIC_API_KEY") {
		t.Fatal("fix should name the key variable")
	}
}

func TestReportNeverHoldsKeyValue(t *testing.T) {
	cfg := config.Default()
	cfg.Provider = config.ProviderOpenAI
	cfg.Driver = config.DriverMock
	cfg.APIKey = "test-secret-value-123"
	cfg.ListenAddr = "127.0.0.1:8080"
	r := Run(context.Background(), cfg, Options{Version: "test"})
	if !r.Ready() {
		t.Fatalf("expected ready, got %+v", r.Checks)
	}
	b, _ := json.Marshal(r)
	if strings.Contains(string(b), "test-secret-value-123") {
		t.Fatal("report leaked the key")
	}
	path, err := Write(t.TempDir(), r)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
}

func TestOpenListenWithoutTokenWarns(t *testing.T) {
	cfg := config.Default()
	cfg.Driver = config.DriverMock
	cfg.ListenAddr = ":8080"
	r := Run(context.Background(), cfg, Options{})
	for _, c := range r.Checks {
		if c.ID == "hud_exposure" && c.Severity == Warn {
			return
		}
	}
	t.Fatal("expected hud_exposure warning")
}

func TestMockSendsNothing(t *testing.T) {
	cfg := config.Default()
	cfg.Driver = config.DriverMock
	r := Run(context.Background(), cfg, Options{})
	if len(r.Egress) != 0 || !strings.Contains(Text(r), "No data leaves this computer") {
		t.Fatalf("mock provider must not list egress hosts, got %v", r.Egress)
	}
}
