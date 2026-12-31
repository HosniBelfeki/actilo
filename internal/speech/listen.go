package speech

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"strings"

	"github.com/HosniBelfeki/actilo/pkg/config"
)

// Listener is the service that turns the microphone into text.
type Listener struct {
	Name  string // for the user, such as "OpenAI"
	kind  string // "openai", "vercel" or "gemini"
	url   string
	model string
	key   string
}

// ListenerFor picks who turns speech into text: the server the user set, else
// the provider of the current model. Claude cannot hear, so with Claude it is
// another provider that has a key. Someone who runs the model on their own
// computer or server never has their voice sent elsewhere. A key only goes to
// its own provider. It reports false when nobody can listen.
func ListenerFor(cfg config.Config) (Listener, bool) {
	if cfg.STTURL != "" {
		name := cfg.STTURL
		if u, err := url.Parse(cfg.STTURL); err == nil && u.Host != "" {
			name = u.Host
		}
		return Listener{Name: name, kind: "openai", url: cfg.STTURL + "/audio/transcriptions", model: cfg.STTModel, key: cfg.STTAPIKey}, true
	}
	stock, _ := config.ProviderDefaults(cfg.Provider)
	if stock == "" || strings.TrimRight(cfg.BaseURL, "/") != stock {
		return Listener{}, false
	}
	if cfg.Provider != config.ProviderAnthropic {
		return listenerAt(cfg.Provider, cfg.APIKey)
	}
	for _, p := range []config.ProviderKind{config.ProviderOpenAI, config.ProviderGemini, config.ProviderOpenRouter, config.ProviderVercel} {
		if l, ok := listenerAt(p, config.OwnKey(p)); ok {
			return l, true
		}
	}
	return Listener{}, false
}

func listenerAt(p config.ProviderKind, key string) (Listener, bool) {
	if key == "" {
		return Listener{}, false
	}
	base, _ := config.ProviderDefaults(p)
	switch p {
	case config.ProviderOpenAI:
		return Listener{Name: "OpenAI", kind: "openai", url: base + "/audio/transcriptions", model: "gpt-transcribe", key: key}, true
	case config.ProviderOpenRouter:
		return Listener{Name: "OpenRouter", kind: "openai", url: base + "/audio/transcriptions", model: "openai/gpt-transcribe", key: key}, true
	case config.ProviderVercel:
		return Listener{Name: "Vercel AI Gateway", kind: "vercel", url: "https://ai-gateway.vercel.sh/v4/ai/transcription-model", model: "openai/gpt-transcribe", key: key}, true
	case config.ProviderGemini, config.ProviderGeminiLive:
		return Listener{Name: "Google Gemini", kind: "gemini", url: base + "/v1beta/models/gemini-transcribe-1:generateContent", model: "gemini-transcribe-1", key: key}, true
	}
	return Listener{}, false
}

// UseModel picks the listener again after the model or a key changed.
func (s *Service) UseModel(cfg config.Config) {
	cfg.STTURL, cfg.STTModel, cfg.STTAPIKey = s.cfg.STTURL, s.cfg.STTModel, s.cfg.STTAPIKey
	l, _ := ListenerFor(cfg)
	if l.url != "" {
		s.pol.AllowURL(l.url)
	}
	s.mu.Lock()
	s.listener = l
	s.mu.Unlock()
}

// Listener returns who turns speech into text, if anybody.
func (s *Service) Listener() (Listener, bool) {
	if s == nil {
		return Listener{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.listener, s.listener.url != ""
}

// STTConfigured reports whether spoken sentences can become text.
func (s *Service) STTConfigured() bool {
	_, ok := s.Listener()
	return ok
}

// Transcribe sends one recorded sentence (WAV) and returns its text.
func (s *Service) Transcribe(ctx context.Context, wav []byte) (string, error) {
	l, ok := s.Listener()
	if !ok {
		return "", ErrDisabled
	}
	body, contentType, err := l.body(wav, s.cfg.STTLang)
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, l.url, bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", contentType)
	switch l.kind {
	case "gemini":
		req.Header.Set("x-goog-api-key", l.key)
	case "vercel":
		req.Header.Set("ai-gateway-protocol-version", "0.0.1")
		req.Header.Set("ai-transcription-model-specification-version", "4")
		req.Header.Set("ai-model-id", l.model)
		fallthrough
	default:
		s.auth(req, l.key)
	}
	res, err := s.client.Do(req)
	if err != nil {
		return "", fmt.Errorf("transcription: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode >= 400 {
		return "", fmt.Errorf("transcription by %s: %s", l.Name, apiError(res))
	}
	var out struct {
		Text       string `json:"text"`
		Candidates []struct {
			Content struct {
				Parts []struct {
					Text string `json:"text"`
				} `json:"parts"`
			} `json:"content"`
		} `json:"candidates"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&out); err != nil {
		return "", errors.New("transcription: unreadable answer")
	}
	for _, c := range out.Candidates {
		for _, p := range c.Content.Parts {
			out.Text += p.Text
		}
	}
	return strings.TrimSpace(out.Text), nil
}

// body builds the request in the form that the service takes.
func (l Listener) body(wav []byte, language string) (body []byte, contentType string, err error) {
	switch l.kind {
	case "vercel":
		body, err = json.Marshal(map[string]any{"audio": wav, "mediaType": "audio/wav"}) // []byte becomes base64
		return body, "application/json", err
	case "gemini":
		body, err = json.Marshal(map[string]any{"contents": []any{map[string]any{"role": "user", "parts": []any{
			map[string]any{"inlineData": map[string]any{"mimeType": "audio/wav", "data": base64.StdEncoding.EncodeToString(wav)}},
		}}}})
		return body, "application/json", err
	}
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, err := mw.CreateFormFile("file", "speech.wav")
	if err != nil {
		return nil, "", err
	}
	if _, err := fw.Write(wav); err != nil {
		return nil, "", err
	}
	_ = mw.WriteField("model", l.model)
	_ = mw.WriteField("response_format", "json")
	if language != "" {
		_ = mw.WriteField("language", language)
	}
	if err := mw.Close(); err != nil {
		return nil, "", err
	}
	return buf.Bytes(), mw.FormDataContentType(), nil
}
