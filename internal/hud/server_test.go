package hud

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/HosniBelfeki/actilo/internal/agent"
	"github.com/HosniBelfeki/actilo/internal/driver"
	"github.com/HosniBelfeki/actilo/internal/provider"
	"github.com/HosniBelfeki/actilo/pkg/config"
	"github.com/gorilla/websocket"
)

func TestHUDHealthAndWebSocketSnapshot(t *testing.T) {
	cfg := config.Default()
	drv := driver.NewMockDriver()
	brain := provider.NewMockBrain()
	eng := agent.NewEngine(cfg, drv, brain)
	srv := NewServer(cfg, drv, brain, eng)

	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	resp, err := http.Get(ts.URL + "/healthz")
	if err != nil {
		t.Fatalf("GET /healthz error = %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}

	var body map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode healthz: %v", err)
	}
	if body["ok"] != true {
		t.Fatalf("unexpected healthz body: %+v", body)
	}

	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/ws"
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("ws dial error = %v", err)
	}
	defer conn.Close()

	var snap map[string]any
	if err := conn.ReadJSON(&snap); err != nil {
		t.Fatalf("ws read snapshot error = %v", err)
	}
	if snap["type"] != "snapshot" || snap["image"] == "" {
		t.Fatalf("expected snapshot with base64 JPEG image, got type=%v", snap["type"])
	}
}

func TestHUDVoiceEndpointAcceptsWAV(t *testing.T) {
	cfg := config.Default()
	drv := driver.NewMockDriver()
	brain := provider.NewMockBrain()
	eng := agent.NewEngine(cfg, drv, brain)
	srv := NewServer(cfg, drv, brain, eng)

	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	dummyWAV := make([]byte, 64)
	copy(dummyWAV[:4], []byte("RIFF"))
	payload, _ := json.Marshal(map[string]string{
		"wav_b64": base64.StdEncoding.EncodeToString(dummyWAV),
	})

	resp, err := http.Post(ts.URL+"/api/voice", "application/json", bytes.NewReader(payload))
	if err != nil {
		t.Fatalf("POST /api/voice error = %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("status = %d, want 202", resp.StatusCode)
	}
}

func newTestServer(t *testing.T, mutate func(*config.Config)) *httptest.Server {
	t.Helper()
	cfg := config.Default()
	if mutate != nil {
		mutate(&cfg)
	}
	drv := driver.NewMockDriver()
	brain := provider.NewMockBrain()
	eng := agent.NewEngine(cfg, drv, brain)
	return httptest.NewServer(NewServer(cfg, drv, brain, eng).Handler())
}

func TestCrossSiteBrowserRequestsAreRejected(t *testing.T) {
	ts := newTestServer(t, nil)
	defer ts.Close()

	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/run", strings.NewReader(`{"goal":"delete everything"}`))
	req.Header.Set("Origin", "https://evil.example.test")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("cross-site POST status = %d, want 403", resp.StatusCode)
	}

	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/ws"
	hdr := http.Header{"Origin": []string{"https://evil.example.test"}}
	if _, _, err := websocket.DefaultDialer.Dial(wsURL, hdr); err == nil {
		t.Fatal("cross-site WebSocket must be refused")
	}

	// Same-host origin is allowed.
	req2, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/modes", nil)
	req2.Header.Set("Origin", ts.URL)
	resp2, err := http.DefaultClient.Do(req2)
	if err != nil {
		t.Fatal(err)
	}
	resp2.Body.Close()
	if resp2.StatusCode != http.StatusOK {
		t.Fatalf("same-origin status = %d", resp2.StatusCode)
	}
}

func TestAPITokenIsRequiredWhenSet(t *testing.T) {
	ts := newTestServer(t, func(c *config.Config) { c.APIToken = "test-token" })
	defer ts.Close()

	resp, err := http.Get(ts.URL + "/api/status")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("no token: status = %d, want 401", resp.StatusCode)
	}

	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/status", nil)
	req.Header.Set("Authorization", "Bearer test-token")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("with token: status = %d", resp.StatusCode)
	}

	// Health and static files stay public.
	resp, err = http.Get(ts.URL + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("healthz status = %d", resp.StatusCode)
	}
}

func TestInstantAndModesEndpoints(t *testing.T) {
	ts := newTestServer(t, nil)
	defer ts.Close()

	resp, err := http.Post(ts.URL+"/api/instant", "application/json", strings.NewReader(`{"text":"scroll down"}`))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var body struct {
		Matched bool `json:"matched"`
		Plan    struct {
			Lines []string `json:"lines"`
		} `json:"plan"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if !body.Matched || len(body.Plan.Lines) != 1 {
		t.Fatalf("unexpected instant reply %+v", body)
	}

	r2, err := http.Get(ts.URL + "/api/modes")
	if err != nil {
		t.Fatal(err)
	}
	defer r2.Body.Close()
	var ms []map[string]any
	if err := json.NewDecoder(r2.Body).Decode(&ms); err != nil || len(ms) != 4 {
		t.Fatalf("modes = %v err=%v", ms, err)
	}
}

func TestModelPicker(t *testing.T) {
	ts := newTestServer(t, nil)
	defer ts.Close()

	resp, err := http.Get(ts.URL + "/api/providers")
	if err != nil {
		t.Fatal(err)
	}
	var pv struct {
		Current   map[string]string `json:"current"`
		Providers []struct {
			ID    string `json:"id"`
			Ready bool   `json:"ready"`
		} `json:"providers"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&pv); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	found := false
	for _, p := range pv.Providers {
		if p.ID == "mock" && p.Ready {
			found = true
		}
	}
	if !found || len(pv.Providers) < 8 {
		t.Fatalf("unexpected providers %+v", pv)
	}

	resp, err = http.Get(ts.URL + "/api/models?provider=mock")
	if err != nil {
		t.Fatal(err)
	}
	var ml struct {
		Models []struct{ ID string } `json:"models"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&ml)
	resp.Body.Close()
	if len(ml.Models) != 1 || ml.Models[0].ID != "demo" {
		t.Fatalf("unexpected mock models %+v", ml)
	}

	resp, err = http.Post(ts.URL+"/api/model", "application/json", strings.NewReader(`{"provider":"mock","model":"demo"}`))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("switch model status %d", resp.StatusCode)
	}
	resp, err = http.Post(ts.URL+"/api/model", "application/json", strings.NewReader(`{"provider":"mock","model":"bad id"}`))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("invalid model id should be refused, got %d", resp.StatusCode)
	}
}
