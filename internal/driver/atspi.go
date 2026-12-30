package driver

import (
	"cmp"
	"math"
	"slices"
	"strings"
)

// The accessibility tree of a Linux desktop (AT-SPI2, over D-Bus) works the
// same on Wayland and on X11. This file turns raw nodes into elements;
// atspi_linux.go reads them.

// atspiNode is one control as an app reports it, in pixels.
type atspiNode struct {
	Role       string
	Name       string
	Value      string
	X, Y, W, H int
}

// atspiControls are the roles a person can act on. The names are the ones
// apps report; newer versions of AT-SPI say "button" for "push button".
var atspiControls = map[string]bool{
	"push button": true, "button": true, "toggle button": true, "push button menu": true,
	"check box": true, "radio button": true, "combo box": true, "link": true,
	"entry": true, "password text": true, "text": true, "spin button": true, "slider": true, "switch": true,
	"menu": true, "menu item": true, "check menu item": true, "radio menu item": true,
	"page tab": true, "list item": true, "tree item": true, "table cell": true, "icon": true,
}

// sortAtspi puts controls in reading order, so the numbers stay the same from
// one read to the next.
func sortAtspi(nodes []atspiNode) {
	slices.SortFunc(nodes, func(a, b atspiNode) int {
		return cmp.Or(cmp.Compare(a.Y, b.Y), cmp.Compare(a.X, b.X), cmp.Compare(a.W*a.H, b.W*b.H), strings.Compare(a.Role+a.Name, b.Role+b.Name))
	})
}

// atspiElements converts nodes to the 0..1000 grid of a w by h screen.
func atspiElements(nodes []atspiNode, w, h int, redactPasswords bool) []Element {
	if w <= 0 || h <= 0 {
		return nil
	}
	var out []Element
	for _, n := range nodes {
		if n.W <= 0 || n.H <= 0 {
			continue
		}
		cx := (float64(n.X) + float64(n.W)/2) / float64(w) * 1000
		cy := (float64(n.Y) + float64(n.H)/2) / float64(h) * 1000
		if cx < 0 || cy < 0 || cx > 1000 || cy > 1000 {
			continue
		}
		e := Element{
			ID:     len(out) + 1,
			Role:   n.Role,
			Label:  strings.TrimSpace(n.Name),
			Value:  strings.TrimSpace(n.Value),
			X:      int(math.Round(cx)),
			Y:      int(math.Round(cy)),
			Width:  int(math.Round(float64(n.W) / float64(w) * 1000)),
			Height: int(math.Round(float64(n.H) / float64(h) * 1000)),
		}
		if n.Role == "password text" {
			e.Redacted = redactPasswords
			e.Value = ""
		}
		out = append(out, e)
	}
	return out
}
