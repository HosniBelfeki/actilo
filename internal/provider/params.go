package provider

import (
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

// maxOutputTokens leaves room for a model that thinks before it answers: the
// thinking counts too, and a small limit would end the reply before its first
// command.
const maxOutputTokens = 8192

// thinkingModels matches the models that think before they answer. They take
// an effort level, and most of them refuse a temperature.
var thinkingModels = regexp.MustCompile(`(^|/)(gpt-([5-9]|\d\d)|o\d|claude-[a-z]+-[5-9]|gemini-)`)

func thinks(model string) bool { return thinkingModels.MatchString(strings.ToLower(model)) }

// chatParams are the settings of a Chat Completions request. OpenAI's own
// service wants max_completion_tokens and refuses max_tokens on its current
// models. Other servers may only know max_tokens.
func chatParams(baseURL, model string) map[string]any {
	p := map[string]any{}
	limit := "max_tokens"
	if u, err := url.Parse(baseURL); err == nil && strings.EqualFold(u.Hostname(), "api.openai.com") {
		limit = "max_completion_tokens"
	}
	p[limit] = maxOutputTokens
	if thinks(model) {
		p["reasoning_effort"] = "low" // short thinking keeps each step quick
	} else {
		p["temperature"] = 0.1
	}
	return p
}

// dropRefused removes the setting that the service just refused, so a model
// with other rules than the ones above still works. It reports whether the
// request changed and is worth sending again.
func dropRefused(payload map[string]any, err error) bool {
	text := err.Error()
	if !strings.Contains(text, "HTTP 400") {
		return false
	}
	_, short := payload["max_tokens"]
	_, long := payload["max_completion_tokens"]
	switch {
	case short && strings.Contains(text, "max_completion_tokens"):
		payload["max_completion_tokens"] = payload["max_tokens"]
		delete(payload, "max_tokens")
		return true
	case long && strings.Contains(text, "max_completion_tokens"):
		payload["max_tokens"] = payload["max_completion_tokens"]
		delete(payload, "max_completion_tokens")
		return true
	}
	for name, mention := range map[string]string{"temperature": "temperature", "reasoning_effort": "reasoning", "output_config": "effort"} {
		if _, sent := payload[name]; sent && strings.Contains(text, mention) {
			delete(payload, name)
			return true
		}
	}
	return false
}

// sendJSON posts payload and returns the open response. A refused setting is
// taken out and the request is sent again, at most three times.
func sendJSON(client *http.Client, name string, payload map[string]any, newRequest func(io.Reader) (*http.Request, error)) (*http.Response, error) {
	for attempt := 0; ; attempt++ {
		body, err := json.Marshal(payload)
		if err != nil {
			return nil, err
		}
		req, err := newRequest(strings.NewReader(string(body)))
		if err != nil {
			return nil, err
		}
		resp, err := send(client, name, req)
		if err == nil || attempt == 3 || !dropRefused(payload, err) {
			return resp, err
		}
	}
}
