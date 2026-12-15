// Package catalog lists the model providers Actilo supports, the environment
// variables each one reads, and its default endpoint and model.
//
// Default models are starting points, not recommendations: pick a model
// with vision support and check it with `actilo doctor --ping`.
package catalog

import (
	"sort"

	"github.com/HosniBelfeki/actilo/pkg/config"
)

// Provider describes one supported backend.
type Provider struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	KeyEnv       []string `json:"key_env"`
	NeedsKey     bool     `json:"needs_key"`
	BaseURL      string   `json:"base_url"`
	DefaultModel string   `json:"default_model"`
	Streaming    bool     `json:"streaming"`
	LiveAudio    bool     `json:"live_audio"`
	Local        bool     `json:"local"`
	Notes        string   `json:"notes,omitempty"`
}

// Providers returns every supported provider, sorted by ID. Base URLs and
// default models are read from the config package so there is one source.
func Providers() []Provider {
	list := []Provider{
		{ID: string(config.ProviderMock), Name: "Offline demo", Streaming: true, Local: true, Notes: "Scripted model for demos and tests. No key, no network."},
		{ID: string(config.ProviderOpenAI), Name: "OpenAI", KeyEnv: []string{"OPENAI_API_KEY"}, NeedsKey: true, Streaming: true},
		{ID: string(config.ProviderAnthropic), Name: "Anthropic", KeyEnv: []string{"ANTHROPIC_API_KEY"}, NeedsKey: true, Streaming: true},
		{ID: string(config.ProviderGemini), Name: "Google Gemini", KeyEnv: []string{"GEMINI_API_KEY", "GOOGLE_API_KEY"}, NeedsKey: true, Streaming: true},
		{ID: string(config.ProviderGeminiLive), Name: "Google Gemini Live", KeyEnv: []string{"GEMINI_API_KEY", "GOOGLE_API_KEY"}, NeedsKey: true, Streaming: true, LiveAudio: true, Notes: "Bidirectional audio over WebSocket."},
		{ID: string(config.ProviderOpenRouter), Name: "OpenRouter", KeyEnv: []string{"OPENROUTER_API_KEY"}, NeedsKey: true, Streaming: true},
		{ID: string(config.ProviderVercel), Name: "Vercel AI Gateway", KeyEnv: []string{"AI_GATEWAY_API_KEY", "VERCEL_AI_GATEWAY_API_KEY"}, NeedsKey: true, Streaming: true},
		{ID: string(config.ProviderOllama), Name: "Ollama (local)", KeyEnv: []string{"OLLAMA_API_KEY"}, Streaming: true, Local: true, Notes: "Runs on your machine. Needs a vision model pulled in Ollama."},
	}
	for i := range list {
		list[i].BaseURL, list[i].DefaultModel = config.ProviderDefaults(config.ProviderKind(list[i].ID))
		list[i].KeyEnv = append([]string{"ACTILO_API_KEY"}, list[i].KeyEnv...)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].ID < list[j].ID })
	return list
}

// Find returns the provider with id.
func Find(id string) (Provider, bool) {
	for _, p := range Providers() {
		if p.ID == id {
			return p, true
		}
	}
	return Provider{}, false
}
