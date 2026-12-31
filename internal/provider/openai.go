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

// OpenAIBrain streams multimodal Chat Completions from OpenAI, OpenRouter,
// Ollama, LM Studio, or vLLM endpoints using Server-Sent Events (SSE),
// emitting each DSL line as soon as its newline arrives.
type OpenAIBrain struct {
	name    string
	baseURL string
	apiKey  string
	model   string
	client  *http.Client
}

// NewOpenAIBrain creates a streaming OpenAI-compatible vision brain.
func NewOpenAIBrain(cfg config.Config) *OpenAIBrain {
	return &OpenAIBrain{
		name:    string(cfg.Provider),
		baseURL: strings.TrimRight(cfg.BaseURL, "/"),
		apiKey:  cfg.APIKey,
		model:   cfg.Model,
		client:  egress.FromEnv(cfg.BaseURL).Client(&http.Client{Timeout: 90 * time.Second}),
	}
}

// Name returns the provider identifier.
func (o *OpenAIBrain) Name() string { return o.name }

// StreamTurn opens a streaming SSE chat completion request with the latest
// desktop frame and sliding-window history.
func (o *OpenAIBrain) StreamTurn(ctx context.Context, in TurnInput) (<-chan StreamChunk, error) {
	messages := make([]map[string]any, 0, len(in.History)+2)
	messages = append(messages, map[string]any{
		"role":    "system",
		"content": SystemPrompt(),
	})

	for _, h := range in.History {
		if len(h.ScreenshotJPEG) > 0 && h.Role == "user" {
			messages = append(messages, map[string]any{
				"role": "user",
				"content": []map[string]any{
					{"type": "text", "text": h.Text},
					{"type": "image_url", "image_url": map[string]any{
						"url":    "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(h.ScreenshotJPEG),
						"detail": "auto",
					}},
				},
			})
		} else {
			messages = append(messages, map[string]any{
				"role":    h.Role,
				"content": h.Text,
			})
		}
	}

	userParts := []map[string]any{
		{"type": "text", "text": FormatObservation(in)},
	}
	if len(in.AudioWAV) > 0 {
		userParts = append(userParts, map[string]any{
			"type": "file",
			"file": map[string]any{
				"file_data": "data:audio/wav;base64," + base64.StdEncoding.EncodeToString(in.AudioWAV),
				"filename":  "voice.wav",
			},
		})
	}
	if len(in.ScreenshotJPEG) > 0 {
		userParts = append(userParts, map[string]any{
			"type": "image_url",
			"image_url": map[string]any{
				"url":    "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(in.ScreenshotJPEG),
				"detail": "auto",
			},
		})
	}
	if len(in.ZoomJPEG) > 0 {
		userParts = append(userParts, map[string]any{
			"type":      "image_url",
			"image_url": map[string]any{"url": "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(in.ZoomJPEG), "detail": "high"},
		})
	}
	messages = append(messages, map[string]any{
		"role":    "user",
		"content": userParts,
	})

	payload := chatParams(o.baseURL, o.model)
	payload["model"] = o.model
	payload["messages"] = messages
	payload["stream"] = true

	resp, err := sendJSON(o.client, "openai", payload, func(body io.Reader) (*http.Request, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, o.baseURL+"/chat/completions", body)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/json")
		if o.apiKey != "" {
			req.Header.Set("Authorization", "Bearer "+o.apiKey)
		}
		if o.name == string(config.ProviderOpenRouter) {
			req.Header.Set("HTTP-Referer", "https://github.com/HosniBelfeki/actilo")
			req.Header.Set("X-Title", "Actilo")
		}
		return req, nil
	})
	if err != nil {
		return nil, err
	}

	ch := make(chan StreamChunk, 16)
	go func() {
		defer close(ch)
		defer resp.Body.Close()
		parseOpenAISSE(ctx, resp.Body, ch)
	}()
	return ch, nil
}

func parseOpenAISSE(ctx context.Context, r io.Reader, ch chan<- StreamChunk) {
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
		if data == "[DONE]" {
			flushLine()
			ch <- StreamChunk{Done: true}
			return
		}

		var ev struct {
			Choices []struct {
				Delta struct {
					Content string `json:"content"`
				} `json:"delta"`
				FinishReason string `json:"finish_reason"`
			} `json:"choices"`
			Error *struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.Unmarshal([]byte(data), &ev); err != nil {
			continue
		}
		if ev.Error != nil {
			ch <- StreamChunk{Err: errors.New(ev.Error.Message)}
			return
		}
		if len(ev.Choices) == 0 {
			continue
		}
		delta := ev.Choices[0].Delta.Content
		for _, chRune := range delta {
			if chRune == '\n' {
				flushLine()
			} else {
				lineBuf.WriteRune(chRune)
			}
		}
		if ev.Choices[0].FinishReason == "length" {
			lineBuf.Reset() // cut in the middle: half a command must not run
		}
	}

	if err := scanner.Err(); err != nil && ctx.Err() == nil {
		ch <- StreamChunk{Err: err}
		return
	}
	flushLine()
	ch <- StreamChunk{Done: true}
}
