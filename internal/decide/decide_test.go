package decide

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestLocalRisk(t *testing.T) {
	l := NewLocal()
	ctx := context.Background()
	risky := []string{`click button "Send"`, `type "transfer 500 EUR to savings"`, `click "Supprimer le compte"`, `click "Place order"`, "أرسل الرسالة"}
	for _, a := range risky {
		if v := l.Risk(ctx, a); !v.Yes || v.Score < RiskThreshold {
			t.Fatalf("expected risky: %q -> %+v", a, v)
		}
	}
	safe := []string{`click "Cancel"`, `type "weather in Tunis"`, `click "Search"`, `click "Sender settings help"`}
	for _, a := range safe {
		if v := l.Risk(ctx, a); v.Yes {
			t.Fatalf("expected safe: %q -> %+v", a, v)
		}
	}
}

func TestLocalAddressed(t *testing.T) {
	l := NewLocal()
	ctx := context.Background()
	if l.AddressedToAgent(ctx, "uh, okay, thanks").Yes {
		t.Fatal("filler must not be addressed to the agent")
	}
	if !l.AddressedToAgent(ctx, "actually put the legend on the right").Yes {
		t.Fatal("steering note must be addressed to the agent")
	}
}

func serve(t *testing.T, content string, status int) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(status)
		fmt.Fprintf(w, `{"choices":[{"message":{"content":%q}}]}`, content)
	}))
}

func TestModelRiskFailsClosedOnBadReply(t *testing.T) {
	srv := serve(t, "I think it is fine", http.StatusOK)
	defer srv.Close()
	m := NewModel(srv.URL, "", "test", time.Second, srv.Client())
	if v := m.Risk(context.Background(), `click "Open"`); !v.Yes {
		t.Fatalf("malformed reply must fail closed, got %+v", v)
	}
}

func TestModelNeverLaxerThanLocal(t *testing.T) {
	srv := serve(t, `{"yes":false,"score":0.1,"reason":"looks fine"}`, http.StatusOK)
	defer srv.Close()
	m := NewModel(srv.URL, "", "test", time.Second, srv.Client())
	if v := m.Risk(context.Background(), `click button "Pay now"`); !v.Yes {
		t.Fatalf("model must not relax a local high risk, got %+v", v)
	}
}

func TestModelFallsBackOnHTTPError(t *testing.T) {
	srv := serve(t, "", http.StatusInternalServerError)
	defer srv.Close()
	m := NewModel(srv.URL, "", "test", time.Second, srv.Client())
	v := m.AddressedToAgent(context.Background(), "open the settings")
	if !v.Yes || v.Source != "local(fallback)" {
		t.Fatalf("expected local fallback, got %+v", v)
	}
}

func TestModelUsesAnswer(t *testing.T) {
	srv := serve(t, "```json\n{\"yes\":true,\"score\":0.8,\"reason\":\"sends email\"}\n```", http.StatusOK)
	defer srv.Close()
	m := NewModel(srv.URL, "", "test", time.Second, srv.Client())
	v := m.Risk(context.Background(), `click "Archive"`)
	if !v.Yes || v.Score != 0.8 {
		t.Fatalf("unexpected verdict %+v", v)
	}
}
