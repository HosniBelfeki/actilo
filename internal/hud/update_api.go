package hud

import (
	"net/http"

	"github.com/HosniBelfeki/actilo/internal/update"
)

// SetUpdates lets the pill say when a newer version is out. Call it before the
// server starts.
func (s *Server) SetUpdates(c *update.Checker) { s.updates = c }

// handleUpdate answers with the newer version, or with an empty one.
func (s *Server) handleUpdate(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{
		"current": Version,
		"latest":  s.updates.Newer(r.Context()),
		"url":     update.PageURL,
	})
}
