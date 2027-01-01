// Package hud provides the embedded Actilo dashboard, the REST/SSE control
// endpoints, and the real-time WebSocket desktop + overlay + audio bridge.
// The message shapes are defined in pkg/protocol.
package hud

import (
	"context"
	"embed"
	"encoding/base64"
	"encoding/json"
	"io/fs"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/HosniBelfeki/actilo/internal/agent"
	"github.com/HosniBelfeki/actilo/internal/driver"
	"github.com/HosniBelfeki/actilo/internal/live"
	"github.com/HosniBelfeki/actilo/internal/phonon"
	"github.com/HosniBelfeki/actilo/internal/provider"
	"github.com/HosniBelfeki/actilo/internal/screen"
	"github.com/HosniBelfeki/actilo/internal/speech"
	"github.com/HosniBelfeki/actilo/internal/update"
	"github.com/HosniBelfeki/actilo/pkg/config"
	"github.com/HosniBelfeki/actilo/pkg/protocol"
	"github.com/gorilla/websocket"
)

//go:embed static/*
var staticFS embed.FS

// Server serves the Actilo live dashboard and control API.
type Server struct {
	cfg       config.Config
	drv       driver.DesktopDriver
	brain     provider.Brain
	engine    *agent.Engine
	processor screen.Processor
	speech    *speech.Service
	local     *phonon.Manager // nil until SetLocalVoice
	upgrader  websocket.Upgrader

	mu      sync.Mutex
	quit    func()
	clients map[*wsClient]struct{}
	uiSubs  map[chan string]struct{}
	runBusy bool
	live    bool // a live conversation is open
	liveSet live.Settings
	updates *update.Checker // nil: never asks
	// overlaySig is the last annotation set sent to clients without frames
	// (the desktop Lens), so it is only re-sent when it changes.
	overlaySig string
}

type wsClient struct {
	conn        *websocket.Conn
	mu          sync.Mutex
	wantsFrames bool
}

func (c *wsClient) writeJSON(v any) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	_ = c.conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	return c.conn.WriteJSON(v)
}

// NewServer constructs the embedded HTTP + WebSocket HUD server.
func NewServer(cfg config.Config, drv driver.DesktopDriver, brain provider.Brain, engine *agent.Engine) *Server {
	s := &Server{
		cfg:       cfg,
		drv:       drv,
		brain:     brain,
		engine:    engine,
		processor: screen.NewProcessor(cfg.CaptureMaxWidth, cfg.JPEGQuality, false),
		speech:    speech.New(cfg),
		clients:   make(map[*wsClient]struct{}),
		uiSubs:    make(map[chan string]struct{}),
		liveSet:   live.FromConfig(cfg),
	}
	s.upgrader = websocket.Upgrader{CheckOrigin: s.originAllowed}
	return s
}

// SetLocalVoice lets the user install and use a voice on this computer. Call
// it before the server starts.
func (s *Server) SetLocalVoice(m *phonon.Manager) {
	s.local = m
	s.speech.UseLocal(m)
}

// TriggerUIEvent broadcasts a control event (such as "toggle_listen") to connected HUD clients.
func (s *Server) TriggerUIEvent(kind string) {
	s.broadcastJSON(map[string]any{
		"type": "ui_trigger",
		"kind": kind,
	})
	s.mu.Lock()
	for ch := range s.uiSubs {
		select {
		case ch <- kind:
		default:
		}
	}
	s.mu.Unlock()
}

// Handler returns the HTTP router for the HUD, health check, API, and WebSocket.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	sub, _ := fs.Sub(staticFS, "static")
	mux.Handle("/", http.FileServer(http.FS(sub)))
	mux.HandleFunc("/healthz", s.handleHealth)
	mux.HandleFunc("/api/status", s.handleStatus)
	mux.HandleFunc("/api/run", s.handleRun)
	mux.HandleFunc("/api/voice", s.handleVoice)
	mux.HandleFunc("/api/speak", s.handleSpeak)
	mux.HandleFunc("/api/speech", s.handleSpeechStatus)
	mux.HandleFunc("/api/speech/local", s.handleLocalVoice)
	mux.HandleFunc("/api/steer", s.handleSteer)
	mux.HandleFunc("/api/stop", s.handleStop)
	mux.HandleFunc("/api/confirm", s.handleConfirm)
	mux.HandleFunc("/api/preferences", s.handlePreferences)
	mux.HandleFunc("/api/reset", s.handleReset)
	mux.HandleFunc("/api/events", s.handleSSE)
	mux.HandleFunc("/api/readiness", s.handleReadiness)
	mux.HandleFunc("/api/modes", s.handleModes)
	mux.HandleFunc("/api/routines", s.handleRoutines)
	mux.HandleFunc("/api/routines/run", s.handleRoutineRun)
	mux.HandleFunc("/api/instant", s.handleInstant)
	mux.HandleFunc("/api/quit", s.handleQuit)
	mux.HandleFunc("/api/providers", s.handleProviders)
	mux.HandleFunc("/api/models", s.handleModels)
	mux.HandleFunc("/api/model", s.handleSetModel)
	mux.HandleFunc("/api/key", s.handleKey)
	mux.HandleFunc("/api/update", s.handleUpdate)
	mux.HandleFunc("/api/live", s.handleLive)
	mux.HandleFunc("/ws", s.handleWS)
	return s.guard(mux)
}

// Run starts the HTTP server and background desktop frame/event broadcaster.
func (s *Server) Run(ctx context.Context) error {
	go s.broadcastLoop(ctx)

	srv := &http.Server{
		Addr:              s.cfg.ListenAddr,
		Handler:           s.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		<-ctx.Done()
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutCtx)
	}()

	err := srv.ListenAndServe()
	if err == http.ErrServerClosed {
		return nil
	}
	return err
}

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"provider": s.engine.Brain().Name(),
		"driver":   s.drv.Capabilities().Name,
		"state":    s.engine.State(),
	})
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	dctx, _ := s.drv.Context(r.Context())
	elems, _ := s.drv.Elements(r.Context(), s.cfg.RedactPasswords)
	writeJSON(w, http.StatusOK, map[string]any{
		"state":        s.engine.State(),
		"provider":     s.engine.Brain().Name(),
		"model":        s.cfg.Model,
		"capabilities": s.drv.Capabilities(),
		"context":      dctx,
		"elements":     elems,
		"overlays":     s.drv.Overlays(),
	})
}

func (s *Server) handleRun(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Goal string `json:"goal"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Goal == "" {
		http.Error(w, "goal is required", http.StatusBadRequest)
		return
	}

	status := "started"
	if !s.startOrSteer(req.Goal, nil) {
		status = "steered"
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"status": status, "goal": req.Goal})
}

// startOrSteer runs goal in the background and reports true, or, while a task
// is running, steers that task and reports false. done gets the result of a
// started run.
func (s *Server) startOrSteer(goal string, done func(agent.RunResult, error)) bool {
	s.mu.Lock()
	if s.runBusy {
		s.mu.Unlock()
		s.engine.Steer(goal)
		return false
	}
	s.runBusy = true
	s.mu.Unlock()

	go func() {
		res, err := s.engine.Run(context.Background(), goal)
		s.mu.Lock()
		s.runBusy = false
		s.mu.Unlock()
		if done != nil {
			done(res, err)
		}
	}()
	return true
}

func (s *Server) handleVoice(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		WAVBase64 string `json:"wav_b64"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.WAVBase64 == "" {
		http.Error(w, "wav_b64 is required", http.StatusBadRequest)
		return
	}
	wav, err := base64.StdEncoding.DecodeString(req.WAVBase64)
	if err != nil || len(wav) < 44 {
		http.Error(w, "invalid base64 wav", http.StatusBadRequest)
		return
	}
	if s.speech.STTConfigured() {
		s.voiceAsText(w, r, wav)
		return
	}
	s.mu.Lock()
	planner := s.cfg.Provider
	s.mu.Unlock()
	// These models take no sound: say so instead of running an empty task.
	switch planner {
	case config.ProviderAnthropic:
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "Claude cannot hear. Add a key from OpenAI, Google Gemini, OpenRouter or Vercel in the model menu, then come back to Claude."})
		return
	case config.ProviderOllama:
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "Ollama cannot hear. Set ACTILO_STT_URL to a speech-to-text server, or pick another provider."})
		return
	}

	s.mu.Lock()
	if s.runBusy {
		s.mu.Unlock()
		s.engine.SteerAudio(wav)
		writeJSON(w, http.StatusAccepted, map[string]any{"status": "steered_voice"})
		return
	}
	s.runBusy = true
	s.mu.Unlock()

	go func() {
		defer func() {
			s.mu.Lock()
			s.runBusy = false
			s.mu.Unlock()
		}()
		_, _ = s.engine.RunAudio(context.Background(), wav)
	}()

	writeJSON(w, http.StatusAccepted, map[string]any{"status": "started_voice", "bytes": len(wav)})
}

func (s *Server) handleSteer(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Note string `json:"note"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Note == "" {
		http.Error(w, "note is required", http.StatusBadRequest)
		return
	}
	s.engine.Steer(req.Note)
	writeJSON(w, http.StatusOK, map[string]any{"status": "steered"})
}

func (s *Server) handleStop(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	s.engine.Stop("Stopped via dashboard")
	writeJSON(w, http.StatusOK, map[string]any{"status": "stopped"})
}

func (s *Server) handleConfirm(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		ConfirmID string `json:"confirm_id"`
		Allow     bool   `json:"allow"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid payload", http.StatusBadRequest)
		return
	}
	ok := s.engine.ResolveConfirm(req.ConfirmID, req.Allow)
	writeJSON(w, http.StatusOK, map[string]any{"resolved": ok})
}

func (s *Server) handlePreferences(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Mode  string `json:"mode"`
		Speed string `json:"speed"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid payload", http.StatusBadRequest)
		return
	}
	s.engine.SetPreferences(req.Mode, req.Speed)
	m, sp := s.engine.Preferences()
	writeJSON(w, http.StatusOK, map[string]any{"mode": m, "speed": sp})
}

func (s *Server) handleReset(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	s.engine.ResetSession()
	writeJSON(w, http.StatusOK, map[string]any{"reset": true})
}

func (s *Server) handleSSE(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")

	evCh, unsub := s.engine.Subscribe()
	defer unsub()

	uiCh := make(chan string, 8)
	s.mu.Lock()
	s.uiSubs[uiCh] = struct{}{}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.uiSubs, uiCh)
		close(uiCh)
		s.mu.Unlock()
	}()

	mode, speed := s.engine.Preferences()
	initData, _ := json.Marshal(map[string]any{
		"type":     "init",
		"protocol": protocol.Version,
		"state":    s.engine.State(),
		"mode":     mode,
		"speed":    speed,
		"provider": s.engine.Brain().Name(),
		"model":    s.cfg.Model,
	})
	_, _ = w.Write([]byte("data: " + string(initData) + "\n\n"))
	flusher.Flush()

	keepAlive := time.NewTicker(15 * time.Second)
	defer keepAlive.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case kind := <-uiCh:
			b, _ := json.Marshal(map[string]any{"type": "ui_trigger", "kind": kind})
			_, _ = w.Write([]byte("data: " + string(b) + "\n\n"))
			flusher.Flush()
		case ev, ok := <-evCh:
			if !ok {
				return
			}
			b, err := json.Marshal(ev)
			if err != nil {
				continue
			}
			_, _ = w.Write([]byte("data: " + string(b) + "\n\n"))
			flusher.Flush()
		case <-keepAlive.C:
			_, _ = w.Write([]byte(": ping\n\n"))
			flusher.Flush()
		}
	}
}

func (s *Server) handleWS(w http.ResponseWriter, r *http.Request) {
	conn, err := s.upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	c := &wsClient{conn: conn, wantsFrames: r.URL.Query().Get("frames") != "0"}
	s.mu.Lock()
	s.clients[c] = struct{}{}
	s.mu.Unlock()

	defer func() {
		s.mu.Lock()
		delete(s.clients, c)
		s.mu.Unlock()
		_ = conn.Close()
	}()

	// Push lightweight status immediately; only capture JPEG if client wants frames
	if c.wantsFrames {
		_ = s.sendFrameToClient(r.Context(), c)
	} else {
		mode, speed := s.engine.Preferences()
		_ = c.writeJSON(map[string]any{
			"type":     "snapshot",
			"protocol": protocol.Version,
			"state":    s.engine.State(),
			"mode":     mode,
			"speed":    speed,
			"provider": s.engine.Brain().Name(),
			"model":    s.cfg.Model,
			"overlays": s.drv.Overlays(),
		})
	}

	for {
		var msg struct {
			Type      string `json:"type"`
			Goal      string `json:"goal"`
			Note      string `json:"note"`
			Mode      string `json:"mode"`
			Speed     string `json:"speed"`
			ConfirmID string `json:"confirm_id"`
			Allow     bool   `json:"allow"`
			X         int    `json:"x"`
			Y         int    `json:"y"`
			PCMBase64 string `json:"pcm_b64"`
			Name      string `json:"name"`
		}
		if err := conn.ReadJSON(&msg); err != nil {
			return
		}
		switch msg.Type {
		case "run":
			if msg.Goal != "" {
				s.startOrSteer(msg.Goal, nil)
			}
		case "steer":
			s.engine.Steer(msg.Note)
		case "prefs":
			s.engine.SetPreferences(msg.Mode, msg.Speed)
		case "reset":
			s.engine.ResetSession()
		case "stop":
			s.engine.Stop("Stopped via Esc / Stop")
		case "confirm":
			s.engine.ResolveConfirm(msg.ConfirmID, msg.Allow)
		case "click":
			dctx, _ := s.drv.Context(r.Context())
			px, py := screen.MapNormalized(msg.X, msg.Y, dctx.ScreenWidth, dctx.ScreenHeight)
			_ = s.drv.Click(r.Context(), px, py, "left", 1)
		case "move_window":
			if mover, ok := s.drv.(interface{ MoveWindowByDelta(string, int, int) }); ok {
				mover.MoveWindowByDelta("Actilo Pilot", msg.X, msg.Y)
			}
		case "minimize_pill":
			if minWin, ok := s.drv.(interface{ MinimizeWindow(string) }); ok {
				minWin.MinimizeWindow("Actilo Pilot")
			}
		case "routine_run":
			if _, err := s.startRoutine(msg.Name); err != nil {
				_ = c.writeJSON(map[string]any{"type": "agent_event", "event": map[string]any{"type": "error", "message": err.Error()}})
			}
		case "audio_pcm":
			if live, ok := s.engine.Brain().(provider.LiveAudioBrain); ok && msg.PCMBase64 != "" {
				if pcm, err := base64.StdEncoding.DecodeString(msg.PCMBase64); err == nil {
					_ = live.SendAudioPCM(r.Context(), pcm)
				}
			}
		}
	}
}

func (s *Server) broadcastLoop(ctx context.Context) {
	evCh, unsub := s.engine.Subscribe()
	defer unsub()

	uiCh := make(chan string, 8)
	s.mu.Lock()
	s.uiSubs[uiCh] = struct{}{}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.uiSubs, uiCh)
		close(uiCh)
		s.mu.Unlock()
	}()

	frameTicker := time.NewTicker(frameInterval())
	defer frameTicker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case ev, ok := <-evCh:
			if !ok {
				return
			}
			s.broadcastJSON(map[string]any{
				"type":  "agent_event",
				"event": ev,
			})
			if ev.Type == "action" || ev.Type == "done" || ev.Type == "confirm_request" || ev.Type == "state" {
				s.broadcastFrame(ctx)
			}
		case <-frameTicker.C:
			s.broadcastFrame(ctx)
			s.broadcastOverlays()
		}
	}
}

func (s *Server) broadcastFrame(ctx context.Context) {
	s.mu.Lock()
	clients := make([]*wsClient, 0, len(s.clients))
	for c := range s.clients {
		if c.wantsFrames {
			clients = append(clients, c)
		}
	}
	s.mu.Unlock()
	if len(clients) == 0 {
		return
	}

	payload := s.buildFramePayload(ctx)
	if payload == nil {
		return
	}
	for _, c := range clients {
		_ = c.writeJSON(payload)
	}
}

func (s *Server) sendFrameToClient(ctx context.Context, c *wsClient) error {
	payload := s.buildFramePayload(ctx)
	if payload == nil {
		return nil
	}
	return c.writeJSON(payload)
}

func (s *Server) buildFramePayload(ctx context.Context) map[string]any {
	img, err := s.drv.Capture(ctx)
	if err != nil {
		return nil
	}
	frame, err := s.processor.Process(img)
	if err != nil {
		return nil
	}
	dctx, _ := s.drv.Context(ctx)
	elems, _ := s.drv.Elements(ctx, s.cfg.RedactPasswords)
	mode, speed := s.engine.Preferences()
	return map[string]any{
		"type":     "snapshot",
		"protocol": protocol.Version,
		"state":    s.engine.State(),
		"mode":     mode,
		"speed":    speed,
		"provider": s.engine.Brain().Name(),
		"model":    s.cfg.Model,
		"image":    base64.StdEncoding.EncodeToString(frame.JPEG),
		"context":  dctx,
		"elements": elems,
		"overlays": s.drv.Overlays(),
	}
}

func (s *Server) broadcastJSON(v any) {
	s.mu.Lock()
	clients := make([]*wsClient, 0, len(s.clients))
	for c := range s.clients {
		clients = append(clients, c)
	}
	s.mu.Unlock()
	for _, c := range clients {
		_ = c.writeJSON(v)
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// frameInterval is how often the dashboard's live screen refreshes:
// ACTILO_FRAME_MS milliseconds (80 to 2000), 450 by default. A lower value
// is smoother and costs more CPU, which suits recording a demo.
func frameInterval() time.Duration {
	if v, err := strconv.Atoi(strings.TrimSpace(os.Getenv("ACTILO_FRAME_MS"))); err == nil && v >= 80 && v <= 2000 {
		return time.Duration(v) * time.Millisecond
	}
	return 450 * time.Millisecond
}
