package egress

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestAllowed(t *testing.T) {
	p := New([]string{"https://api.openai.com/v1"}, []string{"extra.example.test"})
	for _, h := range []string{"api.openai.com", "API.OPENAI.COM:443", "extra.example.test", "127.0.0.1:11434", "localhost", "[::1]:80"} {
		if !p.Allowed(h) {
			t.Fatalf("%s should be allowed", h)
		}
	}
	for _, h := range []string{"evil.example.test", "openai.com", "api.openai.com.evil.test"} {
		if p.Allowed(h) {
			t.Fatalf("%s should be blocked", h)
		}
	}
	if !New(nil, []string{"*"}).Allowed("anything.test") {
		t.Fatal("* must allow all")
	}
}

func TestTransportBlocks(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) }))
	defer srv.Close()

	p := New(nil, nil)
	c := p.Client(srv.Client())
	// Loopback test server is allowed.
	resp, err := c.Get(srv.URL)
	if err != nil {
		t.Fatalf("loopback should pass: %v", err)
	}
	resp.Body.Close()

	_, err = c.Get("http://blocked.example.test/")
	var eb ErrBlocked
	if !errors.As(err, &eb) || eb.Host != "blocked.example.test" {
		t.Fatalf("expected ErrBlocked, got %v", err)
	}
}
