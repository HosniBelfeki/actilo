package hud

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/HosniBelfeki/actilo/internal/agent"
	"github.com/HosniBelfeki/actilo/internal/driver"
	"github.com/HosniBelfeki/actilo/internal/provider"
	"github.com/HosniBelfeki/actilo/pkg/config"
)

// keyServer is an engine that talks to a provider which accepts one key.
func keyServer(t *testing.T, good string) (*Server, *httptest.Server) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("ACTILO_HOME", home)
	t.Setenv("ACTILO_API_KEY", "")
	t.Setenv("OPENAI_API_KEY", "")
	old := ChoicePath
	ChoicePath = filepath.Join(home, "model.json")
	t.Cleanup(func() { ChoicePath = old })
	vendor := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+good {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = io.WriteString(w, `{"data":[{"id":"m1"}]}`)
	}))
	t.Cleanup(vendor.Close)

	cfg := config.Default()
	cfg.Provider, cfg.BaseURL = config.ProviderOpenAI, vendor.URL
	drv, brain := driver.NewMockDriver(), provider.NewMockBrain()
	s := NewServer(cfg, drv, brain, agent.NewEngine(cfg, drv, brain))
	ts := httptest.NewServer(s.Handler())
	t.Cleanup(ts.Close)
	return s, ts
}

func postKey(t *testing.T, ts *httptest.Server, body string) (int, string) {
	t.Helper()
	res, err := http.Post(ts.URL+"/api/key", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(raw)
}

func TestKeyIsCheckedSavedAndUsedAtOnce(t *testing.T) {
	s, ts := keyServer(t, "good-key-123")
	code, body := postKey(t, ts, `{"provider":"openai","key":" good-key-123 "}`)
	if code != http.StatusOK || strings.Contains(body, "good-key") {
		t.Fatalf("%d %s", code, body)
	}
	if s.engine.Brain().Name() != "openai" {
		t.Fatalf("still using %s", s.engine.Brain().Name())
	}
	saved, _ := os.ReadFile(config.UserEnvPath())
	if !strings.Contains(string(saved), "\nOPENAI_API_KEY=good-key-123\n") {
		t.Fatal("the key is not in the settings file")
	}
	choice, _ := os.ReadFile(ChoicePath)
	if len(choice) == 0 || strings.Contains(string(choice), "good-key") {
		t.Fatal("model.json must hold the choice and never the key")
	}
	res, err := http.Get(ts.URL + "/api/providers")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	if strings.Contains(string(raw), "good-key") {
		t.Fatal("the API gives the key back")
	}
	var list struct {
		Providers []providerInfo `json:"providers"`
	}
	_ = json.Unmarshal(raw, &list)
	for _, p := range list.Providers {
		if p.ID == "openai" && (!p.Ready || p.KeyURL == "") {
			t.Fatalf("%+v", p)
		}
	}
}

func TestWrongKeyIsNotSaved(t *testing.T) {
	s, ts := keyServer(t, "good-key-123")
	code, body := postKey(t, ts, `{"provider":"openai","key":"wrong-key-123"}`)
	if code != http.StatusBadGateway || !strings.Contains(body, "does not accept") || strings.Contains(body, "wrong-key") {
		t.Fatalf("%d %s", code, body)
	}
	if _, err := os.Stat(config.UserEnvPath()); err == nil {
		t.Fatal("a refused key was saved")
	}
	if s.engine.Brain().Name() != "mock" {
		t.Fatal("the model changed")
	}
}

func TestKeyFromAnotherComputerOrSiteIsRefused(t *testing.T) {
	s, _ := keyServer(t, "good-key-123")
	send := func(change func(*http.Request)) int {
		r := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/api/key", strings.NewReader(`{"provider":"openai","key":"good-key-123"}`))
		r.RemoteAddr = "127.0.0.1:5000"
		change(r)
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, r)
		return w.Code
	}
	if code := send(func(r *http.Request) { r.RemoteAddr = "192.168.1.20:5000" }); code != http.StatusForbidden {
		t.Errorf("another computer: %d", code)
	}
	if code := send(func(r *http.Request) { r.Header.Set("Origin", "https://evil.example") }); code != http.StatusForbidden {
		t.Errorf("another site: %d", code)
	}
	if code := send(func(*http.Request) {}); code != http.StatusOK {
		t.Errorf("this computer: %d", code)
	}
}
