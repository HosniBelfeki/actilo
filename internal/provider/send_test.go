package provider

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func post(t *testing.T, ctx context.Context, url string) *http.Request {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, strings.NewReader("hello"))
	if err != nil {
		t.Fatal(err)
	}
	return req
}

func TestSendTriesAgainWhenTheServiceIsBusy(t *testing.T) {
	old := retryPause
	retryPause = time.Millisecond
	t.Cleanup(func() { retryPause = old })

	for _, tc := range []struct {
		name       string
		status     int
		failures   int
		retryAfter string
		calls      int
		ok         bool
	}{
		{"busy once", 429, 1, "", 2, true},
		{"overloaded twice", 529, 2, "0", 3, true},
		{"always busy", 503, 9, "", 3, false},
		{"wrong key", 401, 9, "", 1, false},
		{"asks for too long a wait", 429, 9, "3600", 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				if body, _ := io.ReadAll(r.Body); string(body) != "hello" {
					t.Errorf("call %d sent %q", calls, body)
				}
				if calls <= tc.failures {
					w.Header().Set("Retry-After", tc.retryAfter)
					w.WriteHeader(tc.status)
					_, _ = io.WriteString(w, "not now")
				}
			}))
			defer srv.Close()
			resp, err := send(srv.Client(), "test", post(t, context.Background(), srv.URL))
			if resp != nil {
				_ = resp.Body.Close()
			}
			if (err == nil) != tc.ok || calls != tc.calls {
				t.Errorf("%d calls, error = %v; want %d calls, ok = %v", calls, err, tc.calls, tc.ok)
			}
			if err != nil && tc.status != http.StatusUnauthorized && !strings.Contains(err.Error(), "not now") {
				t.Errorf("the reason of the service is lost: %v", err)
			}
		})
	}
}

func TestSendStopsWaitingWhenTheRunIsStopped(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "15")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := send(srv.Client(), "test", post(t, ctx, srv.URL))
	if !errors.Is(err, context.DeadlineExceeded) || time.Since(start) > 5*time.Second {
		t.Errorf("error = %v after %v", err, time.Since(start))
	}
}

func TestSendErrorsDoNotQuoteTheAddress(t *testing.T) {
	_, err := send(&http.Client{Timeout: time.Second}, "test", post(t, context.Background(), "http://127.0.0.1:1/?key=secret-value"))
	if err == nil || strings.Contains(err.Error(), "secret-value") {
		t.Errorf("error = %v", err)
	}
}
