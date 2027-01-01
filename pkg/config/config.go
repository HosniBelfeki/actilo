// Package config provides runtime configuration, provider presets, and safe
// environment/file loading for Actilo.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// ProviderKind identifies which multimodal backend drives the agent.
type ProviderKind string

const (
	ProviderMock       ProviderKind = "mock"
	ProviderOpenAI     ProviderKind = "openai"
	ProviderGemini     ProviderKind = "gemini"
	ProviderGeminiLive ProviderKind = "gemini-live"
	ProviderAnthropic  ProviderKind = "anthropic"
	ProviderOpenRouter ProviderKind = "openrouter"
	ProviderOllama     ProviderKind = "ollama"
	ProviderVercel     ProviderKind = "vercel"
)

// DriverKind identifies which desktop automation driver is used.
type DriverKind string

const (
	DriverAuto    DriverKind = "auto"
	DriverWayland DriverKind = "wayland"
	DriverX11     DriverKind = "x11"
	DriverWindows DriverKind = "windows"
	DriverMacOS   DriverKind = "macos"
	DriverMock    DriverKind = "mock"
)

// Config holds all Actilo engine, driver, safety, and HUD settings.
type Config struct {
	Provider           ProviderKind  `json:"provider"`
	Model              string        `json:"model"`
	BaseURL            string        `json:"base_url"`
	APIKey             string        `json:"-"` // Never serialized to JSON on disk.
	Driver             DriverKind    `json:"driver"`
	Display            string        `json:"display"`
	ListenAddr         string        `json:"listen_addr"`
	MaxSteps           int           `json:"max_steps"`
	KeepScreenshots    int           `json:"keep_screenshots"`
	JPEGQuality        int           `json:"jpeg_quality"`
	CaptureMaxWidth    int           `json:"capture_max_width"`
	GridOverlay        bool          `json:"grid_overlay"`
	SettlePollInterval time.Duration `json:"settle_poll_interval"`
	SettleQuietWindow  time.Duration `json:"settle_quiet_window"`
	SettleTimeout      time.Duration `json:"settle_timeout"`
	ConfirmTimeout     time.Duration `json:"confirm_timeout"`
	ConfirmAllActions  bool          `json:"confirm_all_actions"`
	TrustDesktop       bool          `json:"trust_desktop"` // Linux: allow clicks on controls that could not be read; only for a sandbox
	Commands           bool          `json:"commands"`      // let the agent propose command lines and files; each one needs approval
	MouseTakeoverPx    int           `json:"mouse_takeover_px"`
	Presence           bool          `json:"presence"`      // show who controls the screen while an MCP client does
	AgentBrowser       bool          `json:"agent_browser"` // an MCP client gets a browser profile of its own
	ShareDesktop       bool          `json:"share_desktop"` // an MCP client works in its own window, and the user goes on in others (Windows)
	TraceDir           string        `json:"trace_dir"`
	RedactPasswords    bool          `json:"redact_passwords"`
	VoiceReplies       bool          `json:"voice_replies"`

	// Mode is the interaction mode: drive | background | guide | dry-run.
	Mode string `json:"mode"`
	// InstantShortcuts answers simple requests ("scroll down", "new tab")
	// locally without a model call.
	InstantShortcuts bool `json:"instant_shortcuts"`
	// VerifyDone looks at the screen once more before a task is reported done.
	VerifyDone bool `json:"verify_done"`

	// Decision lane. Empty DeciderModel uses the offline heuristic.
	DeciderModel   string        `json:"decider_model"`
	DeciderBaseURL string        `json:"decider_base_url"`
	DeciderAPIKey  string        `json:"-"`
	DeciderTimeout time.Duration `json:"decider_timeout"`

	// Speech. Both speak OpenAI's audio API, so a local Phonon server
	// (ptts-openai-server), OpenAI itself or any compatible server works.
	// Empty TTSURL: Actilo does not speak. Empty STTURL: microphone audio goes
	// to the planner model, which must then accept audio.
	TTSURL    string `json:"tts_url"`
	TTSModel  string `json:"tts_model"`
	TTSVoice  string `json:"tts_voice"`
	TTSAPIKey string `json:"-"`
	STTURL    string `json:"stt_url"`
	STTModel  string `json:"stt_model"`
	STTAPIKey string `json:"-"`
	STTLang   string `json:"stt_language"`
	// LiveModel is the voice model of a live conversation, on the Vercel AI
	// Gateway. "" turns it off.
	LiveModel string `json:"live_model"`

	// APIToken, when set, is required on every /api and /ws request
	// (Authorization: Bearer <token> or ?token=<token>). Never written to disk.
	APIToken string `json:"-"`
	// RunTimeout stops a task that has not finished in time (0 = no limit).
	RunTimeout time.Duration `json:"run_timeout"`
	// StreamIdleTimeout stops a turn when the model sends nothing for this long.
	StreamIdleTimeout time.Duration `json:"stream_idle_timeout"`

	// AllowedOrigins lists extra browser origins allowed to call the API.
	// Same-host and loopback origins are always allowed.
	AllowedOrigins []string `json:"allowed_origins,omitempty"`
}

// DefaultListenAddr keeps the HUD on this computer: it can drive the desktop,
// so reaching it from the network must be a deliberate choice.
const DefaultListenAddr = "127.0.0.1:8080"

// ListensBeyondLoopback reports whether addr accepts connections from other
// computers.
func ListensBeyondLoopback(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		host = addr
	}
	if strings.EqualFold(host, "localhost") {
		return false
	}
	ip := net.ParseIP(host)
	return ip == nil || !ip.IsLoopback()
}

// Default returns production-ready defaults suitable for both local desktops
// and Docker Xvfb sandboxes.
func Default() Config {
	return Config{
		Provider:           ProviderMock,
		Model:              "gpt-6.2-sol",
		BaseURL:            "https://api.openai.com/v1",
		Driver:             DriverAuto,
		Display:            ":99",
		ListenAddr:         DefaultListenAddr,
		MaxSteps:           60,
		KeepScreenshots:    2,
		JPEGQuality:        75,
		CaptureMaxWidth:    1280,
		GridOverlay:        true,
		SettlePollInterval: 65 * time.Millisecond,
		SettleQuietWindow:  160 * time.Millisecond,
		SettleTimeout:      900 * time.Millisecond,
		ConfirmTimeout:     30 * time.Second,
		ConfirmAllActions:  false,
		Commands:           true,
		MouseTakeoverPx:    40,
		Presence:           true,
		ShareDesktop:       true,
		AgentBrowser:       true,
		TraceDir:           "",
		RedactPasswords:    true,
		VoiceReplies:       false,
		Mode:               "drive",
		InstantShortcuts:   true,
		VerifyDone:         true,
		DeciderTimeout:     2500 * time.Millisecond,
		TTSModel:           "tts-1",
		TTSVoice:           "default",
		STTModel:           "whisper-1",
		LiveModel:          "google/gemini-live-1",
		RunTimeout:         15 * time.Minute,
		StreamIdleTimeout:  45 * time.Second,
	}
}

// DataDir returns the Actilo data folder: $ACTILO_HOME, else ~/.actilo.
func DataDir() string {
	if v := strings.TrimSpace(os.Getenv("ACTILO_HOME")); v != "" {
		return v
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ".actilo"
	}
	return filepath.Join(home, ".actilo")
}

// DefaultConfigPath returns ~/.actilo/config.json when a home directory exists.
func DefaultConfigPath() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return "actilo.config.json"
	}
	return filepath.Join(home, ".actilo", "config.json")
}

// Load merges defaults, optional JSON config file, and environment overrides.
// Environment variables always take precedence over file configuration.
func Load(path string) (Config, error) {
	loadDotEnv(".env")
	if exe, err := os.Executable(); err == nil {
		loadDotEnv(filepath.Join(filepath.Dir(exe), ".env"))
	}
	// Installed apps live in read-only folders, so settings also come from
	// ~/.actilo/.env (the file EnsureUserEnv creates).
	loadDotEnv(UserEnvPath())
	cfg := Default()

	if path != "" {
		data, err := os.ReadFile(path)
		if err == nil {
			if uErr := json.Unmarshal(data, &cfg); uErr != nil {
				return cfg, fmt.Errorf("parse config %s: %w", path, uErr)
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return cfg, fmt.Errorf("read config %s: %w", path, err)
		}
	}

	applyEnv(&cfg)
	cfg.Finalize()
	if err := cfg.Validate(); err != nil {
		return cfg, err
	}
	return cfg, nil
}

// Finalize normalizes provider aliases and applies provider-specific default
// base URLs and models when not explicitly overridden.
func (c *Config) Finalize() {
	switch strings.ToLower(string(c.Provider)) {
	case "vercel-gateway", "ai-gateway", "vercel_ai_gateway":
		c.Provider = ProviderVercel
	}
	applyProviderDefaults(c)
	if k := keyForProvider(c.Provider); k != "" {
		c.APIKey = k
	}
	if strings.TrimSpace(c.Mode) == "" {
		c.Mode = "drive"
	}
}

// HasKey reports whether an API key for p is available in the environment.
func HasKey(p ProviderKind) bool { return keyForProvider(p) != "" }

// KeyFor returns the API key for p from the environment ("" if none). The
// value stays in memory; callers must never log or persist it.
func KeyFor(p ProviderKind) string { return keyForProvider(p) }

// ProviderDefaults returns a provider's standard endpoint and starting model,
// ignoring ACTILO_BASE_URL and ACTILO_MODEL (used when switching providers).
func ProviderDefaults(p ProviderKind) (baseURL, model string) {
	switch p {
	case ProviderVercel:
		return "https://ai-gateway.vercel.sh/v1", "anthropic/claude-sonnet-5.6"
	case ProviderOpenRouter:
		return "https://openrouter.ai/api/v1", "anthropic/claude-sonnet-5.6"
	case ProviderOllama:
		return "http://127.0.0.1:11434/v1", "qwen2.5vl:7b"
	case ProviderGemini:
		return "https://generativelanguage.googleapis.com", "gemini-3.8-flash"
	case ProviderGeminiLive:
		return "https://generativelanguage.googleapis.com", "gemini-live-1"
	case ProviderAnthropic:
		return "https://api.anthropic.com", "claude-sonnet-5-6"
	case ProviderOpenAI:
		return "https://api.openai.com/v1", "gpt-6.2-sol"
	default:
		return "", ""
	}
}

// keyForProvider returns the API key for p from the environment. Only the
// generic ACTILO_API_KEY and the provider's own variables are read, so a key
// for one vendor is never sent to another vendor.
func keyForProvider(p ProviderKind) string {
	if v := strings.TrimSpace(os.Getenv("ACTILO_API_KEY")); v != "" {
		return v
	}
	return OwnKey(p)
}

// OwnKey returns the key set in the provider's own variables. Unlike KeyFor it
// ignores ACTILO_API_KEY, which can belong to any vendor.
func OwnKey(p ProviderKind) string {
	var names []string
	switch p {
	case ProviderVercel:
		names = append(names, "AI_GATEWAY_API_KEY", "VERCEL_AI_GATEWAY_API_KEY")
	case ProviderOpenAI:
		names = append(names, "OPENAI_API_KEY")
	case ProviderGemini, ProviderGeminiLive:
		names = append(names, "GEMINI_API_KEY", "GOOGLE_API_KEY")
	case ProviderAnthropic:
		names = append(names, "ANTHROPIC_API_KEY")
	case ProviderOpenRouter:
		names = append(names, "OPENROUTER_API_KEY")
	case ProviderOllama:
		names = append(names, "OLLAMA_API_KEY")
	}
	for _, n := range names {
		if v := strings.TrimSpace(os.Getenv(n)); v != "" {
			return v
		}
	}
	return ""
}

// Save writes non-secret configuration fields to disk atomically.
func (c Config) Save(path string) error {
	if path == "" {
		path = DefaultConfigPath()
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("create config dir: %w", err)
	}
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Validate checks bounds on all numeric and enum settings.
func (c Config) Validate() error {
	if c.MaxSteps <= 0 {
		return errors.New("max_steps must be > 0")
	}
	if c.KeepScreenshots < 1 {
		return errors.New("keep_screenshots must be >= 1")
	}
	if c.JPEGQuality < 10 || c.JPEGQuality > 100 {
		return errors.New("jpeg_quality must be in [10, 100]")
	}
	if c.CaptureMaxWidth < 320 {
		return errors.New("capture_max_width must be >= 320")
	}
	if c.MouseTakeoverPx < 5 {
		return errors.New("mouse_takeover_px must be >= 5")
	}
	switch strings.ToLower(strings.TrimSpace(c.Mode)) {
	case "", "drive", "act", "background", "bg", "guide", "dry-run", "dryrun", "preview":
	default:
		return fmt.Errorf("mode %q is not one of drive, background, guide, dry-run", c.Mode)
	}
	return nil
}

func applyEnv(cfg *Config) {
	if v := strings.TrimSpace(os.Getenv("ACTILO_PROVIDER")); v != "" {
		cfg.Provider = ProviderKind(strings.ToLower(v))
	}
	if v := strings.TrimSpace(os.Getenv("ACTILO_MODEL")); v != "" {
		cfg.Model = v
	}
	if v := strings.TrimSpace(os.Getenv("ACTILO_BASE_URL")); v != "" {
		cfg.BaseURL = strings.TrimRight(v, "/")
	}
	if v := strings.TrimSpace(os.Getenv("ACTILO_DRIVER")); v != "" {
		cfg.Driver = DriverKind(strings.ToLower(v))
		if cfg.Driver == "mac" || cfg.Driver == "darwin" {
			cfg.Driver = DriverMacOS
		}
	}
	if v := strings.TrimSpace(os.Getenv("DISPLAY")); v != "" {
		cfg.Display = v
	}
	if v := strings.TrimSpace(os.Getenv("ACTILO_DISPLAY")); v != "" {
		cfg.Display = v
	}
	if v := strings.TrimSpace(os.Getenv("ACTILO_LISTEN")); v != "" {
		cfg.ListenAddr = v
	}
	if v := strings.TrimSpace(os.Getenv("ACTILO_TRACE_DIR")); v != "" {
		cfg.TraceDir = v
	}
	if v := strings.TrimSpace(os.Getenv("ACTILO_MAX_STEPS")); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			cfg.MaxSteps = n
		}
	}
	if v := strings.TrimSpace(os.Getenv("ACTILO_JPEG_QUALITY")); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			cfg.JPEGQuality = n
		}
	}
	if v := strings.TrimSpace(os.Getenv("ACTILO_GRID")); v != "" {
		cfg.GridOverlay = parseBool(v, cfg.GridOverlay)
	}
	if v := strings.TrimSpace(os.Getenv("ACTILO_PRESENCE")); v != "" {
		cfg.Presence = parseBool(v, cfg.Presence)
	}
	if v := strings.TrimSpace(os.Getenv("ACTILO_TRUST_DESKTOP")); v != "" {
		cfg.TrustDesktop = parseBool(v, cfg.TrustDesktop)
	}
	if v := strings.TrimSpace(os.Getenv("ACTILO_CONFIRM_ALL")); v != "" {
		cfg.ConfirmAllActions = parseBool(v, cfg.ConfirmAllActions)
	}

	if v := strings.TrimSpace(os.Getenv("ACTILO_MODE")); v != "" {
		cfg.Mode = strings.ToLower(v)
	}
	if v := strings.TrimSpace(os.Getenv("ACTILO_INSTANT")); v != "" {
		cfg.InstantShortcuts = parseBool(v, cfg.InstantShortcuts)
	}
	if v := strings.TrimSpace(os.Getenv("ACTILO_VERIFY_DONE")); v != "" {
		cfg.VerifyDone = parseBool(v, cfg.VerifyDone)
	}
	if v := strings.TrimSpace(os.Getenv("ACTILO_DECIDER_MODEL")); v != "" {
		cfg.DeciderModel = v
	}
	if v := strings.TrimSpace(os.Getenv("ACTILO_DECIDER_BASE_URL")); v != "" {
		cfg.DeciderBaseURL = strings.TrimRight(v, "/")
	}
	if v := strings.TrimSpace(os.Getenv("ACTILO_DECIDER_API_KEY")); v != "" {
		cfg.DeciderAPIKey = v
	}
	applySpeechEnv(cfg)
	if v := strings.TrimSpace(os.Getenv("ACTILO_LIVE_MODEL")); v != "" {
		cfg.LiveModel = v
		if strings.EqualFold(v, "off") {
			cfg.LiveModel = ""
		}
	}
	if v := strings.TrimSpace(os.Getenv("ACTILO_RUN_TIMEOUT")); v != "" {
		if d, err := time.ParseDuration(v); err == nil && d >= 0 {
			cfg.RunTimeout = d
		}
	}
	if v := strings.TrimSpace(os.Getenv("ACTILO_STREAM_IDLE_TIMEOUT")); v != "" {
		if d, err := time.ParseDuration(v); err == nil && d > 0 {
			cfg.StreamIdleTimeout = d
		}
	}
	if v := strings.TrimSpace(os.Getenv("ACTILO_API_TOKEN")); v != "" {
		cfg.APIToken = v
	}
	cfg.AgentBrowser = parseBool(os.Getenv("ACTILO_AGENT_BROWSER"), cfg.AgentBrowser)
	cfg.ShareDesktop = parseBool(os.Getenv("ACTILO_SHARE_DESKTOP"), cfg.ShareDesktop)
	cfg.Commands = parseBool(os.Getenv("ACTILO_COMMANDS"), cfg.Commands)
	if v := strings.TrimSpace(os.Getenv("ACTILO_ALLOWED_ORIGINS")); v != "" {
		cfg.AllowedOrigins = nil
		for _, o := range strings.Split(v, ",") {
			if o = strings.TrimSpace(o); o != "" {
				cfg.AllowedOrigins = append(cfg.AllowedOrigins, o)
			}
		}
	}

	// Auto-upgrade provider from env if ACTILO_PROVIDER was unset and a key exists.
	if strings.TrimSpace(os.Getenv("ACTILO_PROVIDER")) == "" && cfg.Provider == ProviderMock {
		switch {
		case os.Getenv("AI_GATEWAY_API_KEY") != "" || os.Getenv("VERCEL_AI_GATEWAY_API_KEY") != "":
			cfg.Provider = ProviderVercel
		case os.Getenv("OPENAI_API_KEY") != "":
			cfg.Provider = ProviderOpenAI
		case os.Getenv("GEMINI_API_KEY") != "" || os.Getenv("GOOGLE_API_KEY") != "":
			cfg.Provider = ProviderGemini
		case os.Getenv("ANTHROPIC_API_KEY") != "":
			cfg.Provider = ProviderAnthropic
		case os.Getenv("OPENROUTER_API_KEY") != "":
			cfg.Provider = ProviderOpenRouter
		}
	}
}

// applyProviderDefaults fills in the endpoint and model of the provider. A
// value the user chose, in the config file or with a flag, is kept: only an
// empty one or another provider's default is replaced.
func applyProviderDefaults(cfg *Config) {
	baseURL, model := ProviderDefaults(cfg.Provider)
	if baseURL == "" {
		return
	}
	base, mod := stockDefaults()
	if os.Getenv("ACTILO_BASE_URL") == "" && (cfg.BaseURL == "" || base[cfg.BaseURL]) {
		cfg.BaseURL = baseURL
	}
	if os.Getenv("ACTILO_MODEL") == "" && (cfg.Model == "" || mod[cfg.Model]) {
		cfg.Model = model
	}
}

// stockDefaults lists the endpoints and models that Actilo picks by itself.
func stockDefaults() (baseURLs, models map[string]bool) {
	baseURLs, models = map[string]bool{}, map[string]bool{}
	for _, p := range []ProviderKind{ProviderOpenAI, ProviderAnthropic, ProviderGemini, ProviderGeminiLive, ProviderOpenRouter, ProviderVercel, ProviderOllama} {
		b, m := ProviderDefaults(p)
		baseURLs[b], models[m] = true, true
	}
	return baseURLs, models
}

func parseBool(s string, fallback bool) bool {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "1", "true", "yes", "on":
		return true
	case "0", "false", "no", "off":
		return false
	default:
		return fallback
	}
}

// UserEnvPath is the settings file of an installed Actilo: ~/.actilo/.env.
func UserEnvPath() string { return filepath.Join(DataDir(), ".env") }

// userEnvTemplate is written on first launch so people know where their key goes.
const userEnvTemplate = `# Actilo settings. The easy way to add a key is the model button in the pill.
# Or uncomment the line for your model provider here, paste your key, save this
# file, then quit and reopen Actilo. Keys stay on this computer and are only
# sent to the provider they belong to.
#
# OPENAI_API_KEY=
# ANTHROPIC_API_KEY=
# GEMINI_API_KEY=
# OPENROUTER_API_KEY=
# AI_GATEWAY_API_KEY=
#
# Optional: pick a provider and model (run "actilo models" for the list).
# ACTILO_PROVIDER=
# ACTILO_MODEL=
#
# Optional: spoken replies. The easy way is "Install local voice" in the pill's
# More menu. To use a speech server instead, set its address.
# The voice is "default" or a name from http://127.0.0.1:8880/v1/audio/voices
# ACTILO_TTS_URL=http://127.0.0.1:8880/v1
# ACTILO_TTS_VOICE=default
#
# Optional: speech-to-text for the microphone, from any server with an
# OpenAI-compatible /audio/transcriptions. Without it, the provider of your
# model does it: OpenAI, Google Gemini, OpenRouter or Vercel.
# ACTILO_STT_URL=
# ACTILO_STT_MODEL=whisper-1
# ACTILO_STT_API_KEY=
`

// EnsureUserEnv creates ~/.actilo/.env from a commented template when it does
// not exist yet, readable only by the user, and returns its path.
func EnsureUserEnv() (string, error) {
	path := UserEnvPath()
	if _, err := os.Stat(path); err == nil {
		return path, nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return path, err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		if os.IsExist(err) {
			return path, nil
		}
		return path, err
	}
	defer f.Close()
	_, err = f.WriteString(userEnvTemplate)
	return path, err
}

// loadDotEnv reads KEY=VALUE pairs from a .env file into process env if not already set.
func loadDotEnv(path string) {
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		if len(v) >= 2 && ((v[0] == '"' && v[len(v)-1] == '"') || (v[0] == '\'' && v[len(v)-1] == '\'')) {
			v = v[1 : len(v)-1]
		}
		if k != "" && v != "" && os.Getenv(k) == "" {
			_ = os.Setenv(k, v)
		}
	}
}

// applySpeechEnv reads the ACTILO_TTS_* and ACTILO_STT_* variables. A key is
// only sent to the speech server it was set for.
func applySpeechEnv(cfg *Config) {
	if v := strings.TrimSpace(os.Getenv("ACTILO_TTS_URL")); v != "" {
		cfg.TTSURL = strings.TrimRight(v, "/")
	}
	if v := strings.TrimSpace(os.Getenv("ACTILO_TTS_MODEL")); v != "" {
		cfg.TTSModel = v
	}
	if v := strings.TrimSpace(os.Getenv("ACTILO_TTS_VOICE")); v != "" {
		cfg.TTSVoice = v
	}
	if v := strings.TrimSpace(os.Getenv("ACTILO_TTS_API_KEY")); v != "" {
		cfg.TTSAPIKey = v
	}
	if v := strings.TrimSpace(os.Getenv("ACTILO_STT_URL")); v != "" {
		cfg.STTURL = strings.TrimRight(v, "/")
	}
	if v := strings.TrimSpace(os.Getenv("ACTILO_STT_MODEL")); v != "" {
		cfg.STTModel = v
	}
	if v := strings.TrimSpace(os.Getenv("ACTILO_STT_API_KEY")); v != "" {
		cfg.STTAPIKey = v
	}
	if v := strings.TrimSpace(os.Getenv("ACTILO_STT_LANGUAGE")); v != "" {
		cfg.STTLang = v
	}
}
