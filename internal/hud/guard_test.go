package hud

import (
	"net/http"
	"strings"
	"testing"

	"github.com/HosniBelfeki/actilo/pkg/config"
	"github.com/gorilla/websocket"
)

func statusFor(t *testing.T, url, host, origin, token string) int {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Host = host
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

func TestDNSRebindingIsRefused(t *testing.T) {
	ts := newTestServer(t, nil)
	defer ts.Close()

	const host = "attacker.example.test:8080"
	// Browsers leave Origin out of same-origin GET requests, so both forms matter.
	for _, origin := range []string{"", "http://" + host} {
		if got := statusFor(t, ts.URL+"/api/modes", host, origin, ""); got != http.StatusForbidden {
			t.Errorf("origin %q: status = %d, want 403", origin, got)
		}
	}
	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/ws"
	hdr := http.Header{"Host": []string{host}, "Origin": []string{"http://" + host}}
	if conn, _, err := websocket.DefaultDialer.Dial(wsURL, hdr); err == nil {
		conn.Close()
		t.Error("WebSocket with a rebound host must be refused")
	}
}

func TestLocalAndConfiguredHostsAreAllowed(t *testing.T) {
	ts := newTestServer(t, func(c *config.Config) {
		c.ListenAddr = "desk.example.test:8080"
		c.AllowedOrigins = []string{"https://panel.example.test"}
	})
	defer ts.Close()
	for _, host := range []string{"localhost:8080", "127.0.0.1:8095", "[::1]:8080", "[::1]", "192.0.2.10:8080", "desk.example.test:8080", "panel.example.test"} {
		if got := statusFor(t, ts.URL+"/api/modes", host, "", ""); got != http.StatusOK {
			t.Errorf("host %q: status = %d, want 200", host, got)
		}
	}
}

func TestTokenReplacesHostCheck(t *testing.T) {
	ts := newTestServer(t, func(c *config.Config) { c.APIToken = "test-token" })
	defer ts.Close()
	const host = "desk.example.test:8080"
	if got := statusFor(t, ts.URL+"/api/modes", host, "", "test-token"); got != http.StatusOK {
		t.Errorf("with token: status = %d, want 200", got)
	}
	if got := statusFor(t, ts.URL+"/api/modes", host, "", ""); got != http.StatusUnauthorized {
		t.Errorf("without token: status = %d, want 401", got)
	}
}
