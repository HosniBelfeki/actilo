package provider

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

const (
	sendAttempts = 3
	// maxRetryWait is the longest pause a run takes for a busy service. When the
	// service asks for more, the user gets its answer instead of a silent wait.
	maxRetryWait = 20 * time.Second
)

// retryPause is the wait before the second attempt. It doubles after that.
var retryPause = time.Second

// send posts a request to a model service and returns the open response. It
// tries again when the service says that it is busy or when the connection
// failed. Nothing of the answer has
// been used at that point, so no step runs twice.
func send(client *http.Client, name string, req *http.Request) (*http.Response, error) {
	pause := retryPause
	for attempt := 1; ; attempt++ {
		if attempt > 1 && req.GetBody != nil {
			body, err := req.GetBody()
			if err != nil {
				return nil, err
			}
			req.Body = body
		}
		resp, err := client.Do(req)
		if err != nil {
			// The full error quotes the address, which can hold a key.
			var ue *url.Error
			if errors.As(err, &ue) {
				err = ue.Err
			}
			if !lostConnection(err) {
				return nil, fmt.Errorf("%s did not answer: %w", serviceName(name), err)
			}
			if attempt == sendAttempts {
				return nil, Unreachable{Service: serviceName(name), Cause: err}
			}
			client.CloseIdleConnections() // the others are likely dead too
			if err := sleep(req.Context(), pause); err != nil {
				return nil, err
			}
			pause *= 2
			continue
		}
		if resp.StatusCode < 300 {
			return resp, nil
		}
		text, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
		failed := explain(serviceName(name), resp.StatusCode, string(text))

		wait := pause
		if s, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil && s >= 0 {
			wait = max(wait, time.Duration(s)*time.Second)
		}
		if !busy(resp.StatusCode) || noCreditRe.Match(text) || attempt == sendAttempts || wait > maxRetryWait {
			return nil, failed
		}
		if err := sleep(req.Context(), wait); err != nil {
			return nil, err
		}
		pause *= 2
	}
}

// sleep waits, or returns early with an error when the run is stopped.
func sleep(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// busy reports whether the same request can work a moment later.
func busy(status int) bool {
	switch status {
	case http.StatusTooManyRequests, http.StatusInternalServerError, http.StatusBadGateway,
		http.StatusServiceUnavailable, http.StatusGatewayTimeout, 529: // 529 is Anthropic's "overloaded"
		return true
	}
	return false
}
