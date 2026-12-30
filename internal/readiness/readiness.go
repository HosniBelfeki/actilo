// Package readiness checks whether Actilo can run, and says how to fix each
// problem in plain words. The report never contains key values, goals, or
// screen content, so it is safe to paste into an issue.
package readiness

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/HosniBelfeki/actilo/internal/catalog"
	"github.com/HosniBelfeki/actilo/internal/driver"
	"github.com/HosniBelfeki/actilo/internal/egress"
	"github.com/HosniBelfeki/actilo/internal/modes"
	"github.com/HosniBelfeki/actilo/pkg/config"
)

// Severity of a check result.
type Severity string

const (
	OK    Severity = "ok"
	Warn  Severity = "warn"
	Error Severity = "error"
)

// Check is one readiness check.
type Check struct {
	ID       string   `json:"id"`
	Severity Severity `json:"severity"`
	Message  string   `json:"message"`
	Fix      string   `json:"fix,omitempty"`
}

// Report is the full readiness result.
type Report struct {
	Version   string    `json:"version"`
	CheckedAt time.Time `json:"checked_at"`
	OS        string    `json:"os"`
	Provider  string    `json:"provider"`
	Model     string    `json:"model"`
	Mode      string    `json:"mode"`
	Driver    string    `json:"driver"`
	Egress    []string  `json:"egress_hosts"`
	Checks    []Check   `json:"checks"`
	Problems  int       `json:"problems"`
}

// Ready reports whether no check failed with Error.
func (r Report) Ready() bool {
	for _, c := range r.Checks {
		if c.Severity == Error {
			return false
		}
	}
	return true
}

// Options tune Run.
type Options struct {
	Version string
	// Probe allows small local network probes (an Ollama server on loopback).
	// It never contacts a remote host.
	Probe bool
	// Driver, when set, is checked instead of creating a new driver.
	Driver driver.DesktopDriver
}

// Run executes every check for cfg.
func Run(ctx context.Context, cfg config.Config, opt Options) Report {
	r := Report{
		Version:   opt.Version,
		CheckedAt: time.Now().UTC(),
		OS:        runtime.GOOS + "/" + runtime.GOARCH,
		Provider:  string(cfg.Provider),
		Model:     cfg.Model,
		Mode:      string(modes.MustParse(cfg.Mode)),
	}
	add := func(c Check) { r.Checks = append(r.Checks, c) }

	// Provider and key. Only variable names are reported, never values.
	prov, known := catalog.Find(string(cfg.Provider))
	switch {
	case !known:
		add(Check{ID: "provider", Severity: Error, Message: fmt.Sprintf("Unknown provider %q.", cfg.Provider), Fix: "Run `actilo models` to list providers, then set ACTILO_PROVIDER."})
	case prov.NeedsKey && cfg.APIKey == "":
		add(Check{ID: "provider_key", Severity: Error, Message: prov.Name + " needs an API key and none is set.", Fix: "Set one of: " + strings.Join(prov.KeyEnv, ", ") + " (in your shell or a .env file)."})
	case cfg.Provider == config.ProviderMock:
		add(Check{ID: "provider", Severity: Warn, Message: "Using the offline demo model. It follows a script and does not understand your screen.", Fix: "Set ACTILO_PROVIDER and a key to use a real model."})
	default:
		add(Check{ID: "provider", Severity: OK, Message: fmt.Sprintf("%s with model %s.", prov.Name, cfg.Model)})
	}

	// Local model server.
	if cfg.Provider == config.ProviderOllama && opt.Probe {
		if err := probeLocal(ctx, cfg.BaseURL); err != nil {
			add(Check{ID: "ollama", Severity: Error, Message: "Ollama is not answering at " + cfg.BaseURL + ".", Fix: "Start Ollama, then pull a vision model, for example: ollama pull " + cfg.Model})
		} else {
			add(Check{ID: "ollama", Severity: OK, Message: "Ollama answers at " + cfg.BaseURL + "."})
		}
	}

	// Decision lane.
	if cfg.DeciderModel == "" {
		add(Check{ID: "decider", Severity: OK, Message: "Decision lane: offline heuristic (no network)."})
	} else if cfg.DeciderBaseURL == "" {
		add(Check{ID: "decider", Severity: Warn, Message: "ACTILO_DECIDER_MODEL is set without ACTILO_DECIDER_BASE_URL; the offline heuristic is used.", Fix: "Set ACTILO_DECIDER_BASE_URL to an OpenAI-compatible endpoint."})
	} else {
		add(Check{ID: "decider", Severity: OK, Message: "Decision lane: " + cfg.DeciderModel + " (falls back to the offline heuristic)."})
	}

	// Driver.
	drv, err := opt.Driver, error(nil)
	if drv == nil {
		drv, err = driver.NewDriver(cfg)
	}
	if err != nil {
		fix := "Use --driver mock to try Actilo without a desktop, or run the Docker sandbox: docker compose up --build"
		if runtime.GOOS == "darwin" {
			fix = "Actilo uses the screencapture, osascript and open tools that ship with macOS. Check they are on PATH, or use --driver mock."
		}
		if runtime.GOOS == "linux" {
			fix = "Actilo needs GNOME or KDE Plasma on Wayland, or an X11 session with xdotool and scrot. You can also run the Docker sandbox: docker compose up --build"
		}
		add(Check{ID: "driver", Severity: Error, Message: "No desktop driver: " + err.Error(), Fix: fix})
	} else {
		r.Driver = drv.Capabilities().Name
		add(Check{ID: "driver", Severity: OK, Message: "Desktop driver " + r.Driver + " is ready."})
		if p, ok := drv.(interface {
			MissingPermissions(context.Context) []string
		}); ok {
			if missing := p.MissingPermissions(ctx); len(missing) > 0 {
				add(Check{ID: "macos_permissions", Severity: Warn,
					Message: "macOS has not granted " + strings.Join(missing, " and ") + " to the app that runs Actilo.",
					Fix:     "Open System Settings > Privacy & Security, turn on " + strings.Join(missing, " and ") + " for your terminal (or the Actilo app), then quit and reopen it."})
			} else {
				add(Check{ID: "macos_permissions", Severity: OK, Message: "Screen Recording and Accessibility are granted."})
			}
		}
	}

	if cfg.TrustDesktop && (r.Driver == "x11" || r.Driver == "wayland") {
		add(Check{ID: "trust_desktop", Severity: Warn,
			Message: "ACTILO_TRUST_DESKTOP is on: clicks on controls that Actilo cannot read go through without approval.",
			Fix:     "Keep it for a sandbox. On your own computer, remove ACTILO_TRUST_DESKTOP."})
	}

	// Trace folder.
	if cfg.TraceDir != "" {
		if err := writable(cfg.TraceDir); err != nil {
			add(Check{ID: "trace_dir", Severity: Warn, Message: "Cannot write traces to " + cfg.TraceDir + ".", Fix: "Pick a writable folder with --trace-dir or ACTILO_TRACE_DIR."})
		} else {
			add(Check{ID: "trace_dir", Severity: OK, Message: "Traces are written to " + cfg.TraceDir + " (secrets redacted)."})
		}
	}

	// HUD exposure.
	if config.ListensBeyondLoopback(cfg.ListenAddr) {
		if cfg.APIToken == "" {
			add(Check{ID: "hud_exposure", Severity: Warn, Message: "The HUD is reachable from other computers (" + cfg.ListenAddr + ") without an API token. Anyone on your network could drive this desktop.", Fix: "Bind to 127.0.0.1 (--listen 127.0.0.1:8080) or set ACTILO_API_TOKEN."})
		} else {
			add(Check{ID: "hud_exposure", Severity: OK, Message: "The HUD is reachable from other computers and requires an API token."})
		}
	} else {
		add(Check{ID: "hud_exposure", Severity: OK, Message: "The HUD listens on " + cfg.ListenAddr + "."})
	}

	// Egress.
	r.Egress = egress.FromEnv(PlannerURL(cfg), DeciderURL(cfg)).Hosts()

	for _, c := range r.Checks {
		if c.Severity == Error {
			r.Problems++
		}
	}
	return r
}

// PlannerURL is the planner endpoint that receives data, or "" when the
// offline demo model is used.
func PlannerURL(cfg config.Config) string {
	if cfg.Provider == config.ProviderMock {
		return ""
	}
	return cfg.BaseURL
}

// DeciderURL is the decision-lane endpoint that receives data, or "".
func DeciderURL(cfg config.Config) string {
	if cfg.DeciderModel == "" {
		return ""
	}
	return cfg.DeciderBaseURL
}

// Write saves the report as readiness.json in dir.
func Write(dir string, r Report) (string, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	path := filepath.Join(dir, "readiness.json")
	data, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return "", err
	}
	return path, os.WriteFile(path, data, 0o600)
}

// Text renders the report for a terminal.
func Text(r Report) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Actilo %s on %s\n", r.Version, r.OS)
	fmt.Fprintf(&b, "provider=%s model=%s mode=%s driver=%s\n\n", r.Provider, r.Model, r.Mode, defaultStr(r.Driver, "none"))
	for _, c := range r.Checks {
		mark := "ok  "
		switch c.Severity {
		case Warn:
			mark = "warn"
		case Error:
			mark = "FAIL"
		}
		fmt.Fprintf(&b, "[%s] %s\n", mark, c.Message)
		if c.Fix != "" && c.Severity != OK {
			fmt.Fprintf(&b, "       fix: %s\n", c.Fix)
		}
	}
	if len(r.Egress) == 0 {
		b.WriteString("\nNo data leaves this computer.\n")
	} else {
		fmt.Fprintf(&b, "\nData leaves this computer only for: %s\n", strings.Join(r.Egress, ", "))
	}
	if r.Ready() {
		b.WriteString("Ready.\n")
	} else {
		fmt.Fprintf(&b, "%d problem(s) to fix.\n", r.Problems)
	}
	return b.String()
}

func probeLocal(ctx context.Context, baseURL string) error {
	ctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(baseURL, "/")+"/models", nil)
	if err != nil {
		return err
	}
	if !egress.New(nil, nil).Allowed(req.URL.Host) {
		return fmt.Errorf("not a loopback address")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("http %d", resp.StatusCode)
	}
	return nil
}

func writable(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".actilo-check-*")
	if err != nil {
		return err
	}
	name := f.Name()
	f.Close()
	return os.Remove(name)
}

func defaultStr(v, d string) string {
	if v == "" {
		return d
	}
	return v
}
