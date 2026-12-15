package decide

import (
	"net/http"

	"github.com/HosniBelfeki/actilo/internal/egress"
	"github.com/HosniBelfeki/actilo/pkg/config"
)

// New returns the decider configured in cfg: a model-backed decider when
// DeciderModel and DeciderBaseURL are set, else the offline heuristic.
// The model decider's HTTP client only reaches the decider's own host.
func New(cfg config.Config) Decider {
	if cfg.DeciderModel == "" || cfg.DeciderBaseURL == "" {
		return NewLocal()
	}
	key := cfg.DeciderAPIKey
	if key == "" && cfg.DeciderBaseURL == cfg.BaseURL {
		// Same endpoint as the planner: reuse its key. Never send the planner
		// key to a different host.
		key = cfg.APIKey
	}
	client := egress.FromEnv(cfg.DeciderBaseURL).Client(&http.Client{Timeout: cfg.DeciderTimeout + 500e6})
	return NewModel(cfg.DeciderBaseURL, key, cfg.DeciderModel, cfg.DeciderTimeout, client)
}
