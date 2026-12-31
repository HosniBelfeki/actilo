package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/HosniBelfeki/actilo/pkg/config"
)

func TestThinkingModels(t *testing.T) {
	for model, want := range map[string]bool{
		"gpt-6.2-sol": true, "openai/gpt-5.4": true, "o3": true, "claude-sonnet-5-6": true,
		"anthropic/claude-sonnet-5.6": true, "google/gemini-3.8-flash": true,
		"gpt-4o": false, "claude-3-5-sonnet": false, "anthropic/claude-sonnet-4.5": false, "qwen2.5vl:7b": false,
	} {
		if thinks(model) != want {
			t.Errorf("thinks(%q) = %v", model, !want)
		}
	}
}

func TestOpenAIGetsTheTokenLimitItAccepts(t *testing.T) {
	p := chatParams("https://api.openai.com/v1", "gpt-6.2-sol")
	if p["max_completion_tokens"] == nil || p["max_tokens"] != nil || p["temperature"] != nil {
		t.Fatalf("OpenAI's current models refuse these settings: %v", p)
	}
	p = chatParams("http://127.0.0.1:11434/v1", "qwen2.5vl:7b")
	if p["max_tokens"] == nil || p["reasoning_effort"] != nil {
		t.Fatalf("a local server may only know the older settings: %v", p)
	}
}

func collect(t *testing.T, b Brain) (lines []string, err error) {
	t.Helper()
	ch, err := b.StreamTurn(context.Background(), TurnInput{Goal: "x"})
	if err != nil {
		return nil, err
	}
	for c := range ch {
		if c.Err != nil {
			err = c.Err
		}
		if c.Line != "" {
			lines = append(lines, c.Line)
		}
	}
	return lines, err
}

// A model with rules that Actilo does not know must work without an update.
func TestRefusedSettingsAreTakenOut(t *testing.T) {
	var seen []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var p map[string]any
		_ = json.Unmarshal(raw, &p)
		seen = append(seen, p)
		for _, bad := range []string{"temperature", "max_tokens"} {
			if p[bad] != nil {
				w.WriteHeader(http.StatusBadRequest)
				hint := ""
				if bad == "max_tokens" {
					hint = " Use 'max_completion_tokens' instead."
				}
				fmt.Fprintf(w, `{"error":{"message":"Unsupported parameter: '%s' is not supported with this model.%s"}}`, bad, hint)
				return
			}
		}
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"done Ok\"}}]}\n\ndata: [DONE]\n\n")
	}))
	defer srv.Close()
	cfg := config.Default()
	cfg.Provider, cfg.BaseURL, cfg.Model, cfg.APIKey = config.ProviderOpenAI, srv.URL, "future-model", "k"
	lines, err := collect(t, NewOpenAIBrain(cfg))
	if err != nil || len(lines) != 1 {
		t.Fatalf("lines %v, err %v", lines, err)
	}
	last := seen[len(seen)-1]
	if len(seen) != 3 || last["max_completion_tokens"] == nil || last["messages"] == nil {
		t.Fatalf("%d requests, last %v", len(seen), last)
	}
}

// "type Dear Sam, I" is a valid command, but not the one the model meant.
func TestCutReplyDoesNotRunHalfACommand(t *testing.T) {
	sse := func(events ...string) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			for _, e := range events {
				fmt.Fprintf(w, "data: %s\n\n", e)
			}
		}))
	}
	cfg := config.Default()
	cfg.APIKey = "k"

	openai := sse(`{"choices":[{"delta":{"content":"press Tab\ntype Dear Sam, I"}}]}`, `{"choices":[{"delta":{},"finish_reason":"length"}]}`, "[DONE]")
	defer openai.Close()
	cfg.BaseURL = openai.URL
	if lines, _ := collect(t, NewOpenAIBrain(cfg)); len(lines) != 1 || lines[0] != "press Tab" {
		t.Errorf("openai: %q", lines)
	}

	claude := sse(`{"type":"content_block_delta","delta":{"type":"text_delta","text":"press Tab\ntype Dear Sam, I"}}`, `{"type":"message_delta","delta":{"stop_reason":"max_tokens"}}`, `{"type":"message_stop"}`)
	defer claude.Close()
	cfg.BaseURL = claude.URL
	if lines, _ := collect(t, NewAnthropicBrain(cfg)); len(lines) != 1 || lines[0] != "press Tab" {
		t.Errorf("anthropic: %q", lines)
	}

	gemini := sse(`{"candidates":[{"content":{"parts":[{"text":"press Tab\ntype Dear Sam, I"}]},"finishReason":"MAX_TOKENS"}]}`)
	defer gemini.Close()
	cfg.BaseURL = gemini.URL
	if lines, _ := collect(t, NewGeminiBrain(cfg)); len(lines) != 1 || lines[0] != "press Tab" {
		t.Errorf("gemini: %q", lines)
	}
}

func TestClaudeRefusalIsSaid(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, "data: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"refusal\"}}\n\ndata: {\"type\":\"message_stop\"}\n\n")
	}))
	defer srv.Close()
	cfg := config.Default()
	cfg.BaseURL, cfg.APIKey = srv.URL, "k"
	if _, err := collect(t, NewAnthropicBrain(cfg)); err == nil || !strings.Contains(err.Error(), "declined") {
		t.Fatalf("err = %v", err)
	}
}
