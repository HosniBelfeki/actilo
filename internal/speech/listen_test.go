package speech

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/HosniBelfeki/actilo/pkg/config"
)

func noKeys(t *testing.T) {
	for _, n := range []string{"ACTILO_API_KEY", "OPENAI_API_KEY", "GEMINI_API_KEY", "GOOGLE_API_KEY", "OPENROUTER_API_KEY", "AI_GATEWAY_API_KEY", "VERCEL_AI_GATEWAY_API_KEY"} {
		t.Setenv(n, "")
	}
}

func TestWhoListens(t *testing.T) {
	noKeys(t)
	t.Setenv("GEMINI_API_KEY", "gemini-key")
	for name, c := range map[string]struct {
		provider config.ProviderKind
		base     string
		stt      string
		wantName string
		wantKey  string
	}{
		"the provider in use":               {provider: config.ProviderOpenAI, wantName: "OpenAI", wantKey: "planner-key"},
		"openrouter":                        {provider: config.ProviderOpenRouter, wantName: "OpenRouter", wantKey: "planner-key"},
		"vercel":                            {provider: config.ProviderVercel, wantName: "Vercel AI Gateway", wantKey: "planner-key"},
		"claude borrows an ear":             {provider: config.ProviderAnthropic, wantName: "Google Gemini", wantKey: "gemini-key"},
		"a local model stays local":         {provider: config.ProviderOllama},
		"a custom address keeps its key":    {provider: config.ProviderOpenAI, base: "http://10.0.0.5/v1"},
		"the demo sends nothing":            {provider: config.ProviderMock},
		"the user's own server comes first": {provider: config.ProviderOpenAI, stt: "http://127.0.0.1:9000/v1", wantName: "127.0.0.1:9000", wantKey: "stt-key"},
	} {
		cfg := config.Default()
		cfg.Provider, cfg.APIKey, cfg.STTURL, cfg.STTAPIKey = c.provider, "planner-key", c.stt, "stt-key"
		cfg.BaseURL, _ = config.ProviderDefaults(c.provider)
		if c.base != "" {
			cfg.BaseURL = c.base
		}
		l, ok := ListenerFor(cfg)
		if ok != (c.wantName != "") || l.Name != c.wantName || l.key != c.wantKey {
			t.Errorf("%s: got %q (%v)", name, l.Name, ok) // never print a key
		}
	}
}

func TestTranscribeInEachServicesForm(t *testing.T) {
	noKeys(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var in struct {
			Audio     []byte `json:"audio"`
			MediaType string `json:"mediaType"`
			Contents  []struct {
				Parts []struct {
					InlineData struct {
						Data []byte `json:"data"`
					} `json:"inlineData"`
				} `json:"parts"`
			} `json:"contents"`
		}
		_ = json.Unmarshal(raw, &in)
		switch r.URL.Path {
		case "/vercel":
			if string(in.Audio) != "RIFFwav" || r.Header.Get("ai-model-id") != "m" || r.Header.Get("Authorization") != "Bearer k" {
				t.Errorf("vercel request: %s %v", raw, r.Header)
			}
			_, _ = io.WriteString(w, `{"text":" hello ","segments":[]}`)
		case "/gemini":
			if len(in.Contents) != 1 || string(in.Contents[0].Parts[0].InlineData.Data) != "RIFFwav" || r.Header.Get("x-goog-api-key") != "k" || r.Header.Get("Authorization") != "" {
				t.Errorf("gemini request: %s", raw)
			}
			_, _ = io.WriteString(w, `{"candidates":[{"content":{"parts":[{"text":"hel"},{"text":"lo"}]}}]}`)
		}
	}))
	defer srv.Close()
	for _, kind := range []string{"vercel", "gemini"} {
		s := New(config.Default())
		s.listener = Listener{Name: kind, kind: kind, url: srv.URL + "/" + kind, model: "m", key: "k"}
		if text, err := s.Transcribe(context.Background(), []byte("RIFFwav")); err != nil || text != "hello" {
			t.Errorf("%s: %q %v", kind, text, err)
		}
	}
}
