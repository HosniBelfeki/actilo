package hud

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/HosniBelfeki/actilo/internal/catalog"
	"github.com/HosniBelfeki/actilo/internal/live"
	"github.com/HosniBelfeki/actilo/internal/provider"
	"github.com/HosniBelfeki/actilo/pkg/config"
)

// ChoicePath is where the model picked in the UI is saved (provider and
// model id only, never a key). The CLI sets it; empty disables saving.
var ChoicePath = ""

// ModelChoice is the saved picker choice.
type ModelChoice struct {
	Provider string `json:"provider"`
	Model    string `json:"model"`
}

// LoadModelChoice reads the saved choice, if any.
func LoadModelChoice(path string) (ModelChoice, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return ModelChoice{}, false
	}
	var c ModelChoice
	if json.Unmarshal(data, &c) != nil || c.Provider == "" {
		return ModelChoice{}, false
	}
	return c, true
}

func saveModelChoice(path string, c ModelChoice) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return
	}
	data, _ := json.MarshalIndent(c, "", "  ")
	_ = os.WriteFile(path, data, 0o600)
}

type providerInfo struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Ready        bool   `json:"ready"`
	NeedsKey     bool   `json:"needs_key"`
	Local        bool   `json:"local"`
	KeyEnv       string `json:"key_env,omitempty"`
	KeyURL       string `json:"key_url,omitempty"` // where to create a key
	DefaultModel string `json:"default_model,omitempty"`
}

// baseURLFor keeps a custom ACTILO_BASE_URL for the provider Actilo started
// with, and uses the standard endpoint for any other provider.
func (s *Server) baseURLFor(id string) string {
	s.mu.Lock()
	cur := s.cfg
	s.mu.Unlock()
	if id == string(cur.Provider) && cur.BaseURL != "" {
		return cur.BaseURL
	}
	base, _ := config.ProviderDefaults(config.ProviderKind(id))
	return base
}

func (s *Server) handleProviders(w http.ResponseWriter, _ *http.Request) {
	s.mu.Lock()
	cur := s.cfg
	s.mu.Unlock()
	var list []providerInfo
	for _, p := range catalog.Providers() {
		info := providerInfo{ID: p.ID, KeyURL: p.KeyURL, Name: p.Name, NeedsKey: p.NeedsKey, Local: p.Local, DefaultModel: p.DefaultModel}
		info.Ready = !p.NeedsKey || config.HasKey(config.ProviderKind(p.ID))
		if len(p.KeyEnv) > 1 {
			info.KeyEnv = p.KeyEnv[1]
		}
		list = append(list, info)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"current":   map[string]string{"provider": string(cur.Provider), "model": cur.Model},
		"providers": list,
	})
}

func (s *Server) handleModels(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("provider")
	if _, ok := catalog.Find(id); !ok {
		http.Error(w, "unknown provider", http.StatusBadRequest)
		return
	}
	models, err := catalog.LiveModels(r.Context(), id, s.baseURLFor(id))
	if err != nil {
		// Not fatal: the picker still accepts a typed model id.
		writeJSON(w, http.StatusOK, map[string]any{"models": []catalog.Model{}, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"models": models})
}

var errBusyModel = errors.New("finish or stop the current task before switching models")

// SwitchModel builds the requested provider and model and makes the engine
// use it for the next task.
func (s *Server) SwitchModel(providerID, model string) (config.Config, error) {
	p, ok := catalog.Find(providerID)
	if !ok {
		return config.Config{}, errors.New("unknown provider")
	}
	model = strings.TrimSpace(model)
	if model == "" {
		model = p.DefaultModel
	}
	if len(model) > 200 || strings.ContainsAny(model, " \t\r\n") {
		return config.Config{}, errors.New("that does not look like a model id")
	}
	s.mu.Lock()
	busy := s.runBusy
	next := s.cfg
	s.mu.Unlock()
	if busy {
		return config.Config{}, errBusyModel
	}
	if next.Provider != config.ProviderKind(providerID) {
		next.BaseURL, _ = config.ProviderDefaults(config.ProviderKind(providerID))
	}
	next.Provider = config.ProviderKind(providerID)
	next.APIKey = config.KeyFor(next.Provider)
	next.Model = model
	brain, err := provider.NewBrain(next)
	if err != nil {
		return config.Config{}, err
	}
	s.engine.SetBrain(brain)
	s.mu.Lock()
	s.cfg.Provider, s.cfg.Model, s.cfg.BaseURL, s.cfg.APIKey = next.Provider, next.Model, next.BaseURL, next.APIKey
	s.liveSet = live.FromConfig(s.cfg) // a key added in the pill counts too
	s.mu.Unlock()
	s.speech.UseModel(next)
	if ChoicePath != "" {
		saveModelChoice(ChoicePath, ModelChoice{Provider: string(next.Provider), Model: next.Model})
	}
	return next, nil
}

func (s *Server) handleSetModel(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Provider string `json:"provider"`
		Model    string `json:"model"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req); err != nil {
		http.Error(w, "provider and model are required", http.StatusBadRequest)
		return
	}
	next, err := s.SwitchModel(req.Provider, req.Model)
	if err != nil {
		code := http.StatusBadRequest
		if errors.Is(err, errBusyModel) {
			code = http.StatusConflict
		}
		http.Error(w, err.Error(), code)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"provider": string(next.Provider), "model": next.Model})
	s.announceModel(next)
}
