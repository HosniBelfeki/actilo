package hud

import (
	"encoding/json"
	"errors"
	"net"
	"net/http"

	"github.com/HosniBelfeki/actilo/internal/catalog"
	"github.com/HosniBelfeki/actilo/pkg/config"
)

// handleKey checks a key with its provider, saves it on this computer and
// switches to that provider (POST {"provider": "...", "key": "..."}). No
// answer of the API ever holds a key.
func (s *Server) handleKey(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	// A key must not cross a network in plain text.
	if ip := net.ParseIP(remoteHost(r)); ip == nil || !ip.IsLoopback() {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "Add the key on the computer that runs Actilo."})
		return
	}
	var req struct {
		Provider string `json:"provider"`
		Key      string `json:"key"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "provider and key are required"})
		return
	}
	p, ok := catalog.Find(req.Provider)
	if !ok || !p.NeedsKey {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "this provider does not use a key"})
		return
	}
	s.mu.Lock()
	busy := s.runBusy
	s.mu.Unlock()
	if busy {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "Finish or stop the current task first."})
		return
	}
	key, err := config.CleanKey(req.Key)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "That does not look like an API key."})
		return
	}
	if err := catalog.CheckKey(r.Context(), p.ID, s.baseURLFor(p.ID), key); err != nil {
		msg := "Couldn't reach " + p.Name + " to check the key. Nothing was saved."
		if errors.Is(err, catalog.ErrKeyRefused) {
			msg = p.Name + " does not accept this key. Copy it again."
		}
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": msg})
		return
	}
	if err := config.SaveKey(config.ProviderKind(p.ID), key); err != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		return
	}
	catalog.Forget(p.ID)
	next, err := s.SwitchModel(p.ID, "")
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	s.announceModel(next)
	writeJSON(w, http.StatusOK, map[string]string{"provider": string(next.Provider), "model": next.Model})
}

func remoteHost(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// announceModel tells every open page which model is in use now.
func (s *Server) announceModel(next config.Config) {
	s.broadcastJSON(map[string]any{"type": "agent_event", "event": map[string]any{
		"type": "model", "message": next.Model, "meta": map[string]any{"provider": string(next.Provider)},
	}})
}
