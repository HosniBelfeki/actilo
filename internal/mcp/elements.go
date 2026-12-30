package mcp

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/HosniBelfeki/actilo/internal/driver"
)

// listJSON writes one control per line. Indented JSON would cost the agent
// several times as many tokens.
func listJSON(elems []driver.Element) string {
	if len(elems) == 0 {
		return "[]"
	}
	lines := make([]string, len(elems))
	for i, el := range elems {
		b, _ := json.Marshal(el)
		lines[i] = string(b)
	}
	return "[\n" + strings.Join(lines, ",\n") + "\n]"
}

// remember keeps the list the agent sees, which its ids refer to.
func (s *Server) remember(elems []driver.Element) { s.listed = elems }

// sameControl returns the id that the control the agent calls id has in now.
// When the control moved in the list, it is found by its role and label.
func (s *Server) sameControl(id int, now []driver.Element) (int, error) {
	shown, ok := byID(s.listed, id)
	if !ok {
		return id, nil // the agent never saw a list; the id is checked when it runs
	}
	gone := fmt.Errorf("control %d (%s %q) is no longer in the window; nothing was run. List the controls again", id, shown.Role, shown.Label)
	// Some drivers name controls for good, which beats looking for a likeness.
	for i, el := range now {
		same, known := shown.SameControl(el)
		if same {
			return el.ID, nil
		}
		if known && i == len(now)-1 {
			return 0, gone
		}
	}
	if cur, ok := byID(now, id); ok && cur.Role == shown.Role && cur.Label == shown.Label {
		return id, nil
	}
	best, bestDist := 0, 0
	for _, el := range now {
		if el.Role != shown.Role || el.Label != shown.Label {
			continue
		}
		dx, dy := el.X-shown.X, el.Y-shown.Y
		if d := dx*dx + dy*dy; best == 0 || d < bestDist {
			best, bestDist = el.ID, d
		}
	}
	if best == 0 {
		return 0, gone
	}
	return best, nil
}

func byID(elems []driver.Element, id int) (driver.Element, bool) {
	for _, el := range elems {
		if el.ID == id {
			return el, true
		}
	}
	return driver.Element{}, false
}
