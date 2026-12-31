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
	Ref        string // bus name and path of the object
}

// atspiWindow is the window in front with its controls. Box is x, y, width and
// height, as the app reports them.
type atspiWindow struct {
	Title string
	Box   [4]int
	Nodes []atspiNode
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
		e := n.element(len(out)+1, redactPasswords)
		e.X, e.Y = int(math.Round(cx)), int(math.Round(cy))
		e.Width = int(math.Round(float64(n.W) / float64(w) * 1000))
		e.Height = int(math.Round(float64(n.H) / float64(h) * 1000))
		out = append(out, e)
	}
	return out
}

// atspiUnplaced converts nodes of a window whose place is not known.
func atspiUnplaced(nodes []atspiNode, redactPasswords bool) []Element {
	var out []Element
	for _, n := range nodes {
		if n.W <= 0 || n.H <= 0 {
			continue
		}
		e := n.element(len(out)+1, redactPasswords)
		e.NoPosition = true
		out = append(out, e)
	}
	return out
}

func (n atspiNode) element(id int, redactPasswords bool) Element {
	e := Element{ID: id, Role: n.Role, Label: strings.TrimSpace(n.Name), Value: strings.TrimSpace(n.Value), ref: n.Ref}
	if n.Role == "password text" {
		e.Redacted = redactPasswords
		e.Value = ""
	}
	return e
}

// atspiAction picks the action that does what a click does. Names differ from
// toolkit to toolkit. It returns -1 when none fits, so that nothing is pressed
// by guessing.
func atspiAction(names []string) int {
	for _, want := range []string{"click", "press", "dodefault", "jump", "toggle", "select", "open", "activate"} {
		for i, name := range names {
			if strings.ToLower(strings.ReplaceAll(strings.TrimSpace(name), " ", "")) == want {
				return i
			}
		}
	}
	return -1
}

// atspiTakesText reports roles where the first action sends the form, so a
// click must only put the keyboard there.
func atspiTakesText(role string) bool {
	switch role {
	case "entry", "text", "password text", "spin button":
		return true
	}
	return false
}
