package provider

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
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
	if len(in.ScreenshotJPEG) > 0 {
		content = append(content, map[string]any{
			"type": "image",
			"source": map[string]any{
				"type":       "base64",
				"media_type": "image/jpeg",
				"data":       base64.StdEncoding.EncodeToString(in.ScreenshotJPEG),
			},
		})
	}
	messages = append(messages, map[string]any{
		"role":    "user",
		"content": content,
	})

	payload := map[string]any{
		"model":      a.model,
		"max_tokens": 1024,
		"system":     SystemPrompt(),
		"messages":   messages,
		"stream":     true,
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.baseURL+"/v1/messages", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-api-key", a.apiKey)
	req.Header.Set("anthropic-version", "2023-06-01")

	resp, err := a.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("anthropic request: %w", err)
	}
	if resp.StatusCode >= 300 {
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
		return nil, fmt.Errorf("anthropic HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(errBody)))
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
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"delta"`
		}
		if err := json.Unmarshal([]byte(data), &ev); err != nil {
			continue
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
