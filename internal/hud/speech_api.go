package hud

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"
)

// handleSpeak reads a short text aloud through the configured speech server
// and streams the audio back (POST {"text": "...", "voice": "optional"}).
func (s *Server) handleSpeak(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.speech.TTSConfigured() {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "Speech is off. Set ACTILO_TTS_URL to a Phonon or OpenAI-compatible speech server."})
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
	writeJSON(w, http.StatusOK, map[string]any{
		"tts": map[string]any{
			"configured": s.speech.TTSConfigured(),
			"ready":      ttsOK,
			"reason":     reason,
			"voice":      s.speech.Voice(),
		},
		"stt": map[string]any{
			"configured": s.speech.STTConfigured(),
		},
	})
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
