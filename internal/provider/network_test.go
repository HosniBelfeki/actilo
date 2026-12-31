package provider

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/HosniBelfeki/actilo/pkg/config"
)

// A server that hangs up on the first requests, like a network that dropped
// the connection.
func TestALostConnectionIsTriedAgain(t *testing.T) {
	old := retryPause
	retryPause = time.Millisecond
	t.Cleanup(func() { retryPause = old })
	for _, tc := range []struct{ hangUps, calls int }{{1, 2}, {2, 3}, {9, sendAttempts}} {
		var calls atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if body, _ := io.ReadAll(r.Body); string(body) != "hello" {
				t.Errorf("sent %q", body)
			}
			if int(calls.Add(1)) <= tc.hangUps {
				conn, _, _ := w.(http.Hijacker).Hijack()
				_ = conn.(*net.TCPConn).SetLinger(0) // a reset
				_ = conn.Close()
			}
		}))
		resp, err := send(serviceClient(srv.URL), "vercel", post(t, context.Background(), srv.URL))
		if resp != nil {
			_ = resp.Body.Close()
		}
		srv.Close()
		if int(calls.Load()) != tc.calls || (err == nil) != (tc.hangUps < sendAttempts) {
			t.Errorf("%d hang-ups: %d calls, %v", tc.hangUps, calls.Load(), err)
		}
		var lost Unreachable
		if err != nil && (!errors.As(err, &lost) || err.Error() != "The connection to Vercel AI Gateway was lost. Check your internet connection and try again") {
			t.Errorf("error = %v", err)
		}
	}
}

func TestWhatIsNotTheNetworkIsNotTriedAgain(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("sent to a server nobody trusts") }))
	defer srv.Close()
	srv.Config.ErrorLog = nil
	start := time.Now()
	_, err := send(serviceClient(srv.URL), "openai", post(t, context.Background(), srv.URL))
	var lost Unreachable
	if err == nil || errors.As(err, &lost) || time.Since(start) > retryPause {
		t.Errorf("a bad certificate: %v after %s", err, time.Since(start))
	}
	if lostConnection(context.Canceled) || lostConnection(fmt.Errorf("x: %w", context.DeadlineExceeded)) || lostConnection(nil) {
		t.Error("a stop counts as a lost connection")
	}
}

func TestAnswerThatStopsInTheMiddle(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"press Tab\\ntype Dear Sam, I\"}}]}\n\n")
		w.(http.Flusher).Flush()
		time.Sleep(50 * time.Millisecond)
		conn, _, _ := w.(http.Hijacker).Hijack()
		_ = conn.Close()
	}))
	defer srv.Close()
	cfg := config.Default()
	cfg.Provider, cfg.BaseURL, cfg.APIKey = config.ProviderVercel, srv.URL, "k"
	lines, err := collect(t, NewOpenAIBrain(cfg))
	var lost Unreachable
	if !errors.As(err, &lost) || strings.Join(lines, ";") != "press Tab" {
		t.Fatalf("lines %q, err %v", lines, err)
	}
}
