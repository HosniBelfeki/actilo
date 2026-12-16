package hud

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"

	"github.com/HosniBelfeki/actilo/internal/instant"
	"github.com/HosniBelfeki/actilo/internal/modes"
	"github.com/HosniBelfeki/actilo/internal/readiness"
	"github.com/HosniBelfeki/actilo/internal/routine"
	"github.com/HosniBelfeki/actilo/pkg/config"
	"github.com/HosniBelfeki/actilo/pkg/protocol"
)

// Version is reported by /api/readiness. The CLI sets it at start-up.
var Version = "dev"

func (s *Server) routineStore() routine.Store {
	return routine.NewStore(filepath.Join(config.DataDir(), "routines"))
}

func (s *Server) handleReadiness(w http.ResponseWriter, r *http.Request) {
	rep := readiness.Run(r.Context(), s.cfg, readiness.Options{Version: Version, Driver: s.drv})
	writeJSON(w, http.StatusOK, rep)
}

func (s *Server) handleModes(w http.ResponseWriter, _ *http.Request) {
	type entry struct {
		ID    string `json:"id"`
		Label string `json:"label"`
		Acts  bool   `json:"acts"`
	}
	var out []entry
	for _, m := range modes.All() {
		out = append(out, entry{ID: string(m), Label: m.Label(), Acts: m.Acts()})
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleRoutines(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	list, err := s.routineStore().List()
	if err != nil {
		http.Error(w, "cannot read routines", http.StatusInternalServerError)
		return
	}
	if list == nil {
		list = []routine.Routine{}
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) handleRoutineRun(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req protocol.RoutineRunRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req); err != nil || req.Name == "" {
		http.Error(w, "name is required", http.StatusBadRequest)
		return
	}
	status, err := s.startRoutine(req.Name)
	if err != nil {
		code := http.StatusBadRequest
		if errors.Is(err, routine.ErrNotFound) {
			code = http.StatusNotFound
		}
		http.Error(w, err.Error(), code)
		return
	}
	writeJSON(w, status, map[string]any{"status": "started", "name": req.Name})
}

var errBusy = errors.New("a run is already in progress")

// startRoutine loads a routine and runs it in the background.
func (s *Server) startRoutine(name string) (int, error) {
	rt, err := s.routineStore().Get(name)
	if err != nil {
		return 0, err
	}
	cmds, err := rt.Commands()
	if err != nil {
		return 0, err
	}
	s.mu.Lock()
	if s.runBusy {
		s.mu.Unlock()
		return http.StatusConflict, errBusy
	}
	s.runBusy = true
	s.mu.Unlock()
	go func() {
		defer func() {
			s.mu.Lock()
			s.runBusy = false
			s.mu.Unlock()
		}()
		_, _ = s.engine.RunScript(context.Background(), rt.Name, cmds)
	}()
	return http.StatusAccepted, nil
}

// handleInstant reports how a request would be answered locally, without
// running anything. Useful for SDKs and UI hints.
func (s *Server) handleInstant(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req protocol.InstantRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req); err != nil {
		http.Error(w, "text is required", http.StatusBadRequest)
		return
	}
	plan, ok := instant.Match(req.Text)
	writeJSON(w, http.StatusOK, map[string]any{"matched": ok, "plan": plan})
}

// SetQuit enables POST /api/quit (used by actilo pilot so quitting the pill
// stops the engine instead of leaving it running in the background).
func (s *Server) SetQuit(fn func()) {
	s.mu.Lock()
	s.quit = fn
	s.mu.Unlock()
	if fn != nil {
		s.engine.SetQuitHook(s.Quit)
	}
}

// Quit stops the run and calls the quit function, if one is set.
func (s *Server) Quit() {
	s.mu.Lock()
	fn := s.quit
	s.mu.Unlock()
	s.engine.Stop("Actilo is closing")
	if fn != nil {
		fn()
	}
}

func (s *Server) handleQuit(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	s.mu.Lock()
	enabled := s.quit != nil
	s.mu.Unlock()
	if !enabled {
		http.Error(w, "quit is only available in actilo pilot", http.StatusNotFound)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"quitting": true})
	go s.Quit()
}
