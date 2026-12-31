package provider

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/HosniBelfeki/actilo/internal/egress"
	"github.com/HosniBelfeki/actilo/pkg/config"
)

// AnthropicBrain streams multimodal responses from Anthropic Messages SSE API.
type AnthropicBrain struct {
	baseURL string
	apiKey  string
	model   string
	client  *http.Client
}

// NewAnthropicBrain creates a streaming Anthropic Claude vision client.
func NewAnthropicBrain(cfg config.Config) *AnthropicBrain {
	return &AnthropicBrain{
		baseURL: strings.TrimRight(cfg.BaseURL, "/"),
		apiKey:  cfg.APIKey,
		model:   cfg.Model,
		client:  egress.FromEnv(cfg.BaseURL).Client(&http.Client{Timeout: 90 * time.Second}),
	}
}

// Name returns "anthropic".
func (a *AnthropicBrain) Name() string { return "anthropic" }

// StreamTurn streams DSL commands from /v1/messages.
func (a *AnthropicBrain) StreamTurn(ctx context.Context, in TurnInput) (<-chan StreamChunk, error) {
	messages := make([]map[string]any, 0, len(in.History)+1)
	for _, h := range in.History {
		messages = append(messages, map[string]any{
			"role":    h.Role,
			"content": h.Text,
		})
	}

	content := []map[string]any{
		{"type": "text", "text": FormatObservation(in)},
	}
	for _, picture := range [][]byte{in.ScreenshotJPEG, in.ZoomJPEG} {
		if len(picture) == 0 {
			continue
		}
		content = append(content, map[string]any{
			"type": "image",
			"source": map[string]any{
				"type":       "base64",
				"media_type": "image/jpeg",
				"data":       base64.StdEncoding.EncodeToString(picture),
			},
		})
	}
	messages = append(messages, map[string]any{
		"role":    "user",
		"content": content,
	})

	payload := map[string]any{
		"model":      a.model,
		"max_tokens": maxOutputTokens,
		"system":     SystemPrompt(),
		"messages":   messages,
		"stream":     true,
	}
	if thinks(a.model) {
		payload["output_config"] = map[string]any{"effort": "low"} // short thinking keeps each step quick
	}

	resp, err := sendJSON(a.client, "anthropic", payload, func(body io.Reader) (*http.Request, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.baseURL+"/v1/messages", body)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("x-api-key", a.apiKey)
		req.Header.Set("anthropic-version", "2023-06-01")
		return req, nil
	})
	if err != nil {
		return nil, err
	}

	ch := make(chan StreamChunk, 16)
	go func() {
		defer close(ch)
		defer resp.Body.Close()
		parseAnthropicSSE(ctx, resp.Body, ch)
	}()
	return ch, nil
}

func parseAnthropicSSE(ctx context.Context, r io.Reader, ch chan<- StreamChunk) {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64*1024), 2*1024*1024)

	var lineBuf strings.Builder
	flushLine := func() {
		raw := strings.TrimSpace(lineBuf.String())
		lineBuf.Reset()
		if raw == "" || strings.HasPrefix(raw, "```") {
			return
		}
		select {
		case ch <- StreamChunk{Line: raw}:
		case <-ctx.Done():
		}
	}

	for scanner.Scan() {
		if ctx.Err() != nil {
			return
		}
		row := scanner.Text()
		if !strings.HasPrefix(row, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(row, "data:"))
		var ev struct {
			Type  string `json:"type"`
			Delta struct {
				Type       string `json:"type"`
				Text       string `json:"text"`
				StopReason string `json:"stop_reason"`
			} `json:"delta"`
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.Unmarshal([]byte(data), &ev); err != nil {
			continue
		}
		if ev.Type == "error" {
			ch <- StreamChunk{Err: errors.New(ev.Error.Message)}
			return
		}
		switch ev.Delta.StopReason {
		case "max_tokens":
			lineBuf.Reset() // cut in the middle: half a command must not run
		case "refusal":
			ch <- StreamChunk{Err: errors.New("Claude declined this request")}
			return
		}
		if ev.Type == "message_stop" {
			flushLine()
			ch <- StreamChunk{Done: true}
			return
		}
		if ev.Type == "content_block_delta" && ev.Delta.Type == "text_delta" {
			for _, r := range ev.Delta.Text {
				if r == '\n' {
					flushLine()
				} else {
					lineBuf.WriteRune(r)
				}
			}
		}
	}
	if err := scanner.Err(); err != nil && ctx.Err() == nil {
		ch <- StreamChunk{Err: err}
		return
	}
	flushLine()
	ch <- StreamChunk{Done: true}
}
