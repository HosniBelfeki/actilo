package hud

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/HosniBelfeki/actilo/internal/phonon"
)

// handleSpeak reads a short text aloud through the configured speech server
// and streams the audio back (POST {"text": "...", "voice": "optional"}).
func (s *Server) handleSpeak(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.speech.TTSConfigured() {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "Speech is off. Install the local voice, or set ACTILO_TTS_URL to an OpenAI-compatible speech server."})
		return
	}
	var req struct {
		Text  string `json:"text"`
		Voice string `json:"voice"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&req); err != nil || strings.TrimSpace(req.Text) == "" {
		http.Error(w, "text is required", http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	audio, contentType, err := s.speech.Speak(ctx, req.Text, strings.TrimSpace(req.Voice))
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error()})
		return
	}
	defer audio.Close()
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	// Stream as it arrives: Phonon sends audio while it is still generating.
	buf := make([]byte, 16<<10)
	flusher, _ := w.(http.Flusher)
	for {
		n, rerr := audio.Read(buf)
		if n > 0 {
			if _, werr := w.Write(buf[:n]); werr != nil {
				return
			}
			if flusher != nil {
				flusher.Flush()
			}
		}
		if rerr != nil {
			return
		}
	}
}

// handleSpeechStatus tells the UI whether Actilo can speak and listen.
func (s *Server) handleSpeechStatus(w http.ResponseWriter, r *http.Request) {
	ttsOK, reason := s.speech.TTSStatus(r.Context())
	local := s.local.Status()
	voice := s.speech.Voice()
	listener, canListen := s.speech.Listener()
	if local.Installed {
		voice = local.Voice
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"tts": map[string]any{
			"configured": s.speech.TTSConfigured(),
			"ready":      ttsOK,
			"reason":     reason,
			"voice":      voice,
		},
		"local": local,
		"live":  s.liveStatus(),
		"stt": map[string]any{
			"configured": canListen,
			"by":         listener.Name,
		},
	})
}

// handleLocalVoice installs or removes the voice on this computer (POST
// {"action": "install"} or {"action": "remove"}). An install runs in the
// background: follow it with GET /api/speech. Removing during an install
// cancels it.
func (s *Server) handleLocalVoice(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.local == nil {
		writeJSON(w, http.StatusNotImplemented, map[string]any{"error": phonon.ErrUnsupported.Error()})
		return
	}
	var req struct {
		Action string `json:"action"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&req); err != nil {
		http.Error(w, "action is required", http.StatusBadRequest)
		return
	}
	var err error
	switch req.Action {
	case "install":
		err = s.local.Start()
	case "remove":
		err = s.local.Remove()
	default:
		http.Error(w, "action must be install or remove", http.StatusBadRequest)
		return
	}
	switch {
	case errors.Is(err, phonon.ErrBusy): // already on its way
	case errors.Is(err, phonon.ErrUnsupported):
		writeJSON(w, http.StatusNotImplemented, map[string]any{"error": err.Error()})
		return
	case err != nil:
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusAccepted, s.local.Status())
}

// voiceAsText transcribes one spoken sentence with the speech-to-text server
// and then treats it exactly like typed text: a new task, or a steering note
// when a task is running. The planner model never receives the audio.
func (s *Server) voiceAsText(w http.ResponseWriter, r *http.Request, wav []byte) {
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	text, err := s.speech.Transcribe(ctx, wav)
	if err != nil {
		status := http.StatusBadGateway
		if errors.Is(err, context.DeadlineExceeded) {
			status = http.StatusGatewayTimeout
		}
		writeJSON(w, status, map[string]any{"error": err.Error()})
		return
	}
	if text == "" {
		writeJSON(w, http.StatusOK, map[string]any{"status": "silence", "text": ""})
		return
	}

	s.mu.Lock()
	if s.runBusy {
		s.mu.Unlock()
		s.engine.Steer(text)
		writeJSON(w, http.StatusAccepted, map[string]any{"status": "steered", "text": text})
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
		_, _ = s.engine.Run(context.Background(), text)
	}()
	writeJSON(w, http.StatusAccepted, map[string]any{"status": "started", "text": text})
}

// broadcastOverlays sends the current annotations to clients that do not take
// frames (the desktop Lens draws them), only when they changed.
func (s *Server) broadcastOverlays() {
	shapes := s.drv.Overlays()
	raw, err := json.Marshal(shapes)
	if err != nil {
		return
	}
	sig := string(raw)
	s.mu.Lock()
	if sig == s.overlaySig {
		s.mu.Unlock()
		return
	}
	s.overlaySig = sig
	clients := make([]*wsClient, 0, len(s.clients))
	for c := range s.clients {
		if !c.wantsFrames {
			clients = append(clients, c)
		}
	}
	s.mu.Unlock()
	msg := map[string]any{"type": "overlays", "overlays": shapes}
	for _, c := range clients {
		_ = c.writeJSON(msg)
	}
}
