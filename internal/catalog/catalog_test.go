package catalog

import "testing"

func TestProvidersHaveEndpoints(t *testing.T) {
	ps := Providers()
	if len(ps) < 8 {
		t.Fatalf("expected at least 8 providers, got %d", len(ps))
	}
	for _, p := range ps {
		if p.ID != "mock" && p.BaseURL == "" {
			t.Fatalf("%s has no base URL", p.ID)
		}
		if p.KeyEnv[0] != "ACTILO_API_KEY" {
			t.Fatalf("%s: ACTILO_API_KEY must come first", p.ID)
		}
	}
	if p, ok := Find("ollama"); !ok || !p.Local || p.NeedsKey {
		t.Fatalf("ollama entry wrong: %+v", p)
	}
}
