package provider

import (
	"strings"
	"testing"
)

func TestRefusalsSayWhatToDo(t *testing.T) {
	for name, c := range map[string]struct {
		status int
		body   string
		want   []string
		not    string
	}{
		"budget of a gateway key": {402, `{"error":{"message":"API key budget exceeded. Current spend: $2.02, limit: $2.00. To keep sending requests, raise it (https://example.com/long).","type":"quota_for_entity_exceeded"}}`,
			[]string{"spending limit", "Spent $2.02 of $2.00", "model menu"}, "https://"},
		"openai without credit":   {429, `{"error":{"message":"You exceeded your current quota","code":"insufficient_quota"}}`, []string{"no credit left"}, "HTTP"},
		"claude without credit":   {400, `{"type":"error","error":{"type":"invalid_request_error","message":"Your credit balance is too low to access the Anthropic API."}}`, []string{"no credit left"}, "HTTP"},
		"wrong key":               {401, `{"error":{"message":"Incorrect API key provided: abc"}}`, []string{"does not accept this key"}, "abc"},
		"retired model":           {404, `{"error":{"message":"model: old"}}`, []string{"does not offer this model"}, "{"},
		"a setting":               {400, `{"error":{"message":"Unsupported parameter: 'max_tokens'"}}`, []string{"HTTP 400", "max_tokens"}, "{"},
		"an error that is a text": {500, `{"error":"model crashed"}`, []string{"HTTP 500", "model crashed"}, "{"},
		"no body":                 {502, "", []string{"HTTP 502"}, ": "},
	} {
		got := explain("Svc", c.status, c.body).Error()
		for _, w := range c.want {
			if !strings.Contains(got, w) {
				t.Errorf("%s: %q lacks %q", name, got, w)
			}
		}
		if strings.Contains(got, c.not) {
			t.Errorf("%s: %q holds %q", name, got, c.not)
		}
	}
}
