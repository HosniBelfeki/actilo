package provider

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/HosniBelfeki/actilo/internal/egress"
	"github.com/HosniBelfeki/actilo/pkg/config"
	"github.com/gorilla/websocket"
)

// GeminiBrain streams multimodal responses from Google Gemini streamGenerateContent.
type GeminiBrain struct {
	baseURL string
	apiKey  string
	model   string
	client  *http.Client
}

// NewGeminiBrain creates a streaming Gemini REST/SSE brain.
func NewGeminiBrain(cfg config.Config) *GeminiBrain {
	return &GeminiBrain{
		baseURL: strings.TrimRight(cfg.BaseURL, "/"),
		apiKey:  cfg.APIKey,
		model:   cfg.Model,
		client:  egress.FromEnv(cfg.BaseURL).Client(&http.Client{Timeout: 90 * time.Second}),
	}
}

// Name returns "gemini".
func (g *GeminiBrain) Name() string { return "gemini" }

// StreamTurn streams DSL actions from Gemini streamGenerateContent?alt=sse.
func (g *GeminiBrain) StreamTurn(ctx context.Context, in TurnInput) (<-chan StreamChunk, error) {
	parts := []map[string]any{
		{"text": FormatObservation(in)},
	}
	for _, picture := range [][]byte{in.ScreenshotJPEG, in.ZoomJPEG} {
		if len(picture) == 0 {
			continue
		}
		parts = append(parts, map[string]any{
			"inlineData": map[string]any{
				"mimeType": "image/jpeg",
				"data":     base64.StdEncoding.EncodeToString(picture),
			},
		})
	}

	contents := make([]map[string]any, 0, len(in.History)+1)
	for _, h := range in.History {
		role := "user"
		if h.Role == "assistant" || h.Role == "model" {
			role = "model"
		}
		contents = append(contents, map[string]any{
			"role":  role,
			"parts": []map[string]any{{"text": h.Text}},
		})
	}
	contents = append(contents, map[string]any{
		"role":  "user",
		"parts": parts,
	})

	payload := map[string]any{
		"systemInstruction": map[string]any{
			"parts": []map[string]any{{"text": SystemPrompt()}},
		},
		"contents":         contents,
		"generationConfig": geminiParams(g.model),
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}

	endpoint := fmt.Sprintf("%s/v1beta/models/%s:streamGenerateContent?alt=sse", g.baseURL, url.PathEscape(g.model))

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	// In a header and not in the address, which ends up in logs.
	req.Header.Set("x-goog-api-key", g.apiKey)

	resp, err := send(g.client, "gemini", req)
	if err != nil {
		return nil, err
	}

	ch := make(chan StreamChunk, 16)
	go func() {
		defer close(ch)
		defer resp.Body.Close()
		parseGeminiSSE(ctx, resp.Body, ch)
	}()
	return ch, nil
}

// geminiParams are the settings of a request. Gemini 3 and later take a
// thinking level and want the default temperature.
func geminiParams(model string) map[string]any {
	if strings.HasPrefix(model, "gemini-1") || strings.HasPrefix(model, "gemini-2") {
		return map[string]any{"temperature": 0.1}
	}
	return map[string]any{"thinkingConfig": map[string]any{"thinkingLevel": "low"}}
}

func parseGeminiSSE(ctx context.Context, r io.Reader, ch chan<- StreamChunk) {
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
			Candidates []struct {
				Content struct {
					Parts []struct {
						Text string `json:"text"`
					} `json:"parts"`
				} `json:"content"`
				FinishReason string `json:"finishReason"`
			} `json:"candidates"`
		}
		if err := json.Unmarshal([]byte(data), &ev); err != nil || len(ev.Candidates) == 0 {
			continue
		}
		for _, p := range ev.Candidates[0].Content.Parts {
			for _, r := range p.Text {
				if r == '\n' {
					flushLine()
				} else {
					lineBuf.WriteRune(r)
				}
			}
		}
		if ev.Candidates[0].FinishReason == "MAX_TOKENS" {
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

// GeminiLiveBrain connects over Gemini Multimodal Live WebSocket
// (BidiGenerateContent), streaming 16 kHz PCM audio and live JPEG screenshots
// over one persistent low-latency duplex connection.
type GeminiLiveBrain struct {
	apiKey   string
	model    string
	wsURL    string
	mu       sync.Mutex
	conn     *websocket.Conn
	audioOut chan []byte
}

// NewGeminiLiveBrain creates a bidirectional Gemini Live WebSocket client.
func NewGeminiLiveBrain(cfg config.Config) *GeminiLiveBrain {
	model := cfg.Model
	if !strings.HasPrefix(model, "models/") {
		model = "models/" + model
	}
	wsURL := fmt.Sprintf("wss://generativelanguage.googleapis.com/ws/google.ai.generativelanguage.v1beta.GenerativeService.BidiGenerateContent?key=%s",
		url.QueryEscape(cfg.APIKey))
	return &GeminiLiveBrain{
		apiKey:   cfg.APIKey,
		model:    model,
		wsURL:    wsURL,
		audioOut: make(chan []byte, 32),
	}
}

// Name returns "gemini-live".
func (gl *GeminiLiveBrain) Name() string { return "gemini-live" }

// AudioOut exposes raw audio chunks returned by Gemini Live for spoken feedback.
func (gl *GeminiLiveBrain) AudioOut() <-chan []byte { return gl.audioOut }

func (gl *GeminiLiveBrain) ensureConnected(ctx context.Context) (*websocket.Conn, error) {
	gl.mu.Lock()
	defer gl.mu.Unlock()
	if gl.conn != nil {
		return gl.conn, nil
	}
	conn, _, err := websocket.DefaultDialer.DialContext(ctx, gl.wsURL, nil)
	if err != nil {
		// The address of the live service holds the key, so an error that quotes
		// it must not get through.
		if key := url.QueryEscape(gl.apiKey); key != "" && strings.Contains(err.Error(), key) {
			err = errors.New(strings.ReplaceAll(err.Error(), key, "[key]"))
		}
		return nil, fmt.Errorf("gemini-live dial: %w", err)
	}
	setup := map[string]any{
		"setup": map[string]any{
			"model": gl.model,
			"generationConfig": map[string]any{
				"responseModalities": []string{"TEXT"},
			},
			"systemInstruction": map[string]any{
				"parts": []map[string]any{{"text": SystemPrompt()}},
			},
		},
	}
	if err := conn.WriteJSON(setup); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("gemini-live setup: %w", err)
	}
	gl.conn = conn
	return conn, nil
}

// SendAudioPCM streams 16 kHz little-endian mono PCM chunks into the live session.
func (gl *GeminiLiveBrain) SendAudioPCM(ctx context.Context, pcm16k []byte) error {
	conn, err := gl.ensureConnected(ctx)
	if err != nil {
		return err
	}
	gl.mu.Lock()
	defer gl.mu.Unlock()
	return conn.WriteJSON(map[string]any{
		"realtimeInput": map[string]any{
			"mediaChunks": []map[string]any{{
				"mimeType": "audio/pcm;rate=16000",
				"data":     base64.StdEncoding.EncodeToString(pcm16k),
			}},
		},
	})
}

// StreamTurn pushes the fresh desktop frame + observation over the open live
// WebSocket and streams back DSL commands as the model emits turn parts.
func (gl *GeminiLiveBrain) StreamTurn(ctx context.Context, in TurnInput) (<-chan StreamChunk, error) {
	conn, err := gl.ensureConnected(ctx)
	if err != nil {
		return nil, err
	}

	parts := []map[string]any{{"text": FormatObservation(in)}}
	for _, picture := range [][]byte{in.ScreenshotJPEG, in.ZoomJPEG} {
		if len(picture) == 0 {
			continue
		}
		parts = append(parts, map[string]any{
			"inlineData": map[string]any{
				"mimeType": "image/jpeg",
				"data":     base64.StdEncoding.EncodeToString(picture),
			},
		})
	}

	gl.mu.Lock()
	err = conn.WriteJSON(map[string]any{
		"clientContent": map[string]any{
			"turns":        []map[string]any{{"role": "user", "parts": parts}},
			"turnComplete": true,
		},
	})
	gl.mu.Unlock()
	if err != nil {
		gl.mu.Lock()
		_ = conn.Close()
		gl.conn = nil
		gl.mu.Unlock()
		return nil, fmt.Errorf("gemini-live write: %w", err)
	}

	ch := make(chan StreamChunk, 16)
	go func() {
		defer close(ch)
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

		for {
			if ctx.Err() != nil {
				return
			}
			_, rawMsg, err := conn.ReadMessage()
			if err != nil {
				ch <- StreamChunk{Err: err}
				return
			}
			var msg struct {
				SetupComplete any `json:"setupComplete"`
				ServerContent *struct {
					TurnComplete bool `json:"turnComplete"`
					ModelTurn    *struct {
						Parts []struct {
							Text       string `json:"text"`
							InlineData *struct {
								MimeType string `json:"mimeType"`
								Data     string `json:"data"`
							} `json:"inlineData"`
						} `json:"parts"`
					} `json:"modelTurn"`
				} `json:"serverContent"`
			}
			if err := json.Unmarshal(rawMsg, &msg); err != nil {
				continue
			}
			if msg.ServerContent == nil {
				continue
			}
			if msg.ServerContent.ModelTurn != nil {
				for _, p := range msg.ServerContent.ModelTurn.Parts {
					if p.InlineData != nil && strings.HasPrefix(p.InlineData.MimeType, "audio/") {
						if pcm, dErr := base64.StdEncoding.DecodeString(p.InlineData.Data); dErr == nil {
							select {
							case gl.audioOut <- pcm:
							default:
							}
						}
					}
					for _, r := range p.Text {
						if r == '\n' {
							flushLine()
						} else {
							lineBuf.WriteRune(r)
						}
					}
				}
			}
			if msg.ServerContent.TurnComplete {
				flushLine()
				ch <- StreamChunk{Done: true}
				return
			}
		}
	}()
	return ch, nil
}
