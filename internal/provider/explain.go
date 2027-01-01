package provider

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"

	"github.com/HosniBelfeki/actilo/internal/redact"
)

// noCreditRe finds the ways services say that the money is used up. Some of
// them say it with a status that means something else.
var noCreditRe = regexp.MustCompile(`(?i)budget exceeded|quota_for_entity_exceeded|insufficient_quota|insufficient[_ ]credits?|credit balance is too low|exceeded your current quota|spending limit|billing_hard_limit`)

// explain turns a refusal of a model service into one sentence that says what
// the user can do. The service's own words stay in it when they add something.
func explain(service string, status int, body string) error {
	said := serviceMessage(body)
	switch {
	case status == http.StatusPaymentRequired || noCreditRe.MatchString(body):
		return fmt.Errorf("%s: this key has no credit left or reached its spending limit. Raise the limit on the provider's page, or pick another provider in the model menu.%s", service, amounts(said))
	case status == http.StatusUnauthorized:
		return fmt.Errorf("%s does not accept this key. Paste a new one in the model menu", service)
	case status == http.StatusNotFound:
		return fmt.Errorf("%s does not offer this model to your key. Pick another one in the model menu", service)
	case status == http.StatusTooManyRequests:
		return fmt.Errorf("%s: too many requests for now. Try again in a minute (HTTP 429): %s", service, said)
	}
	if said == "" {
		return fmt.Errorf("%s answered with an error (HTTP %d)", service, status)
	}
	return errors.New(fmt.Sprintf("%s answered with an error (HTTP %d): %s", service, status, said))
}

// serviceMessage takes the message out of an error answer, in one short line.
func serviceMessage(body string) string {
	var e struct {
		Error json.RawMessage `json:"error"`
	}
	text := body
	if json.Unmarshal([]byte(body), &e) == nil && len(e.Error) > 0 {
		var inner struct {
			Message string `json:"message"`
		}
		var plain string
		if json.Unmarshal(e.Error, &inner) == nil && inner.Message != "" {
			text = inner.Message
		} else if json.Unmarshal(e.Error, &plain) == nil && plain != "" {
			text = plain
		}
	}
	text = redact.String(strings.Join(strings.Fields(text), " "))
	if r := []rune(text); len(r) > 300 {
		text = string(r[:300]) + "…"
	}
	return text
}

var amountsRe = regexp.MustCompile(`(?i)spend: (\$[0-9.,]*[0-9]), limit: (\$[0-9.,]*[0-9])`)

// amounts repeats what was spent and allowed, when the service says it.
func amounts(said string) string {
	if m := amountsRe.FindStringSubmatch(said); m != nil {
		return fmt.Sprintf(" Spent %s of %s", m[1], m[2])
	}
	return ""
}

var serviceNames = map[string]string{
	"openai": "OpenAI", "anthropic": "Anthropic", "gemini": "Google Gemini", "openrouter": "OpenRouter",
	"vercel": "Vercel AI Gateway", "ollama": "Ollama",
}

func serviceName(id string) string {
	if n, ok := serviceNames[id]; ok {
		return n
	}
	return id
}
