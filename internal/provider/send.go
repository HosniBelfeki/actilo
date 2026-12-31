package provider

import (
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
// tries again when the service says that it is busy. Nothing of the answer has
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
			return nil, fmt.Errorf("%s did not answer: %w", serviceName(name), err)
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
		timer := time.NewTimer(wait)
		select {
		case <-timer.C:
		case <-req.Context().Done():
			timer.Stop()
			return nil, req.Context().Err()
		}
		pause *= 2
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
