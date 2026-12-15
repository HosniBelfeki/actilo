package catalog

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/HosniBelfeki/actilo/internal/egress"
	"github.com/HosniBelfeki/actilo/pkg/config"
)

// Model is one model a provider offers.
type Model struct {
	ID     string `json:"id"`
	Name   string `json:"name,omitempty"`
	Vision *bool  `json:"vision,omitempty"` // nil when the provider does not say
}

type cached struct {
	models []Model
	at     time.Time
}

var (
	liveMu    sync.Mutex
	liveCache = map[string]cached{}
)

// LiveModels asks the provider at baseURL which models it offers, using the
// key from the environment. Results are cached for ten minutes. The request
// goes only to that base URL.
func LiveModels(ctx context.Context, providerID, baseURL string) ([]Model, error) {
	liveMu.Lock()
	if c, ok := liveCache[providerID]; ok && time.Since(c.at) < 10*time.Minute {
		liveMu.Unlock()
		return c.models, nil
	}
	liveMu.Unlock()

	cfg := config.Default()
	cfg.Provider = config.ProviderKind(providerID)
	cfg.BaseURL = baseURL
	cfg.APIKey = config.KeyFor(cfg.Provider)
	if p, ok := Find(providerID); !ok {
		return nil, fmt.Errorf("unknown provider %q", providerID)
	} else if p.NeedsKey && cfg.APIKey == "" {
		return nil, fmt.Errorf("no API key for %s", p.Name)
	}

	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	client := egress.FromEnv(cfg.BaseURL).Client(&http.Client{Timeout: 12 * time.Second})

	var models []Model
	var err error
	switch cfg.Provider {
	case config.ProviderMock:
		models = []Model{{ID: "demo", Name: "Offline demo"}}
	case config.ProviderAnthropic:
		models, err = anthropicModels(ctx, client, cfg)
	case config.ProviderGemini, config.ProviderGeminiLive:
		models, err = geminiModels(ctx, client, cfg, cfg.Provider == config.ProviderGeminiLive)
	default: // OpenAI-compatible: OpenAI, OpenRouter, Vercel AI Gateway, Ollama
		models, err = openAIModels(ctx, client, cfg)
	}
	if err != nil {
		return nil, err
	}
	sort.SliceStable(models, func(i, j int) bool { return models[i].ID < models[j].ID })
	liveMu.Lock()
	liveCache[providerID] = cached{models: models, at: time.Now()}
	liveMu.Unlock()
	return models, nil
}

func getJSON(ctx context.Context, client *http.Client, rawURL string, headers map[string]string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("model list: HTTP %d", resp.StatusCode)
	}
	return json.Unmarshal(body, out)
}

func openAIModels(ctx context.Context, client *http.Client, cfg config.Config) ([]Model, error) {
	var out struct {
		Data []struct {
			ID           string `json:"id"`
			Name         string `json:"name"`
			Architecture *struct {
				InputModalities []string `json:"input_modalities"`
			} `json:"architecture"`
			Type string `json:"type"`
		} `json:"data"`
	}
	headers := map[string]string{}
	if cfg.APIKey != "" {
		headers["Authorization"] = "Bearer " + cfg.APIKey
	}
	if err := getJSON(ctx, client, strings.TrimRight(cfg.BaseURL, "/")+"/models", headers, &out); err != nil {
		return nil, err
	}
	models := make([]Model, 0, len(out.Data))
	for _, d := range out.Data {
		if d.ID == "" || (d.Type != "" && d.Type != "language") {
			continue // skip embedding and image-generation models when the provider labels them
		}
		m := Model{ID: d.ID, Name: d.Name}
		if d.Architecture != nil {
			v := false
			for _, mod := range d.Architecture.InputModalities {
				if mod == "image" {
					v = true
				}
			}
			m.Vision = &v
		}
		models = append(models, m)
	}
	return models, nil
}

func anthropicModels(ctx context.Context, client *http.Client, cfg config.Config) ([]Model, error) {
	var out struct {
		Data []struct {
			ID          string `json:"id"`
			DisplayName string `json:"display_name"`
		} `json:"data"`
	}
	headers := map[string]string{"x-api-key": cfg.APIKey, "anthropic-version": "2023-06-01"}
	if err := getJSON(ctx, client, strings.TrimRight(cfg.BaseURL, "/")+"/v1/models?limit=100", headers, &out); err != nil {
		return nil, err
	}
	models := make([]Model, 0, len(out.Data))
	for _, d := range out.Data {
		models = append(models, Model{ID: d.ID, Name: d.DisplayName})
	}
	return models, nil
}

func geminiModels(ctx context.Context, client *http.Client, cfg config.Config, live bool) ([]Model, error) {
	var out struct {
		Models []struct {
			Name        string   `json:"name"`
			DisplayName string   `json:"displayName"`
			Methods     []string `json:"supportedGenerationMethods"`
		} `json:"models"`
	}
	u := strings.TrimRight(cfg.BaseURL, "/") + "/v1beta/models?pageSize=200"
	if err := getJSON(ctx, client, u, map[string]string{"x-goog-api-key": cfg.APIKey}, &out); err != nil {
		return nil, err
	}
	want := "generateContent"
	if live {
		want = "bidiGenerateContent"
	}
	var models []Model
	for _, m := range out.Models {
		for _, meth := range m.Methods {
			if meth == want {
				models = append(models, Model{ID: strings.TrimPrefix(m.Name, "models/"), Name: m.DisplayName})
				break
			}
		}
	}
	return models, nil
}
