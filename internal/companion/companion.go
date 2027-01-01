// Package companion defines the Actilo Lens: the on-screen companion that
// shows where Actilo is about to act and what it is doing.
//
// The Lens has two parts. A small reticle marks the exact point being acted
// on. A liquid-glass lens floats beside it on a short tether and carries the
// state: its rim color, its glyph and a plain-words caption. Every renderer
// (the dashboard, the native Windows overlay, the pill) reads the same states.
package companion

import (
	"fmt"
	"net/url"
	"strings"
	"unicode/utf8"

	"github.com/HosniBelfeki/actilo/internal/dsl"
)

// State is one companion state.
type State string

const (
	Idle      State = "idle"      // resting near the pointer, quiet glass
	Listening State = "listening" // voice bars follow your voice
	Thinking  State = "thinking"  // a light caustic sweeps the rim
	Working   State = "working"   // reticle locks on, lens glides with a wake
	Approval  State = "approval"  // amber, countdown ring drains, waits for you
	DryRun    State = "dry_run"   // ghost lens with a dashed rim, nothing happens
	Guide     State = "guide"     // lagoon, points and explains
	Error     State = "error"     // coral, says what went wrong in plain words
	Done      State = "done"      // check draws in, then the lens rests
	Handoff   State = "handoff"   // you moved the mouse: control is yours
)

// All lists every state in display order.
func All() []State {
	return []State{Idle, Listening, Thinking, Working, Approval, DryRun, Guide, Error, Done, Handoff}
}

// Style is how a renderer should draw a state.
type Style struct {
	Name    string `json:"name"`
	Color   string `json:"color"`   // rim and dot color (hex)
	Glyph   string `json:"glyph"`   // g-arc, bars, dots, pointer, hold, eye, target, alert, check, hand
	Caption string `json:"caption"` // default caption
	Motion  string `json:"motion"`  // one short line describing the motion
}

var styles = map[State]Style{
	Idle:      {"Idle", "#7C5CFF", "g-arc", "", "Rests beside your pointer and breathes slowly"},
	Listening: {"Listening", "#22D3EE", "bars", "Listening", "Voice bars follow your voice"},
	Thinking:  {"Thinking", "#7C5CFF", "dots", "Planning", "A light caustic sweeps around the rim"},
	Working:   {"Working", "#22D3EE", "pointer", "Working", "Reticle locks on, the lens glides and leaves a wake"},
	Approval:  {"Needs your OK", "#F5B83D", "hold", "Needs your OK", "Amber ring drains as the countdown runs"},
	DryRun:    {"Dry run", "#A78BFA", "eye", "Dry run", "Ghost lens with a dashed rim; nothing is clicked"},
	Guide:     {"Guide", "#2DD4BF", "target", "Showing you", "Points and explains, never acts"},
	Error:     {"Error", "#FF5D73", "alert", "Something went wrong", "One coral flash and plain words"},
	Done:      {"Done", "#34D399", "check", "Done", "The check draws in, then the lens rests"},
	Handoff:   {"Your turn", "#B8C4DA", "hand", "You have control", "Dims and steps aside when you move the mouse"},
}

// StyleOf returns the style for s (Idle for unknown states).
func StyleOf(s State) Style {
	if st, ok := styles[s]; ok {
		return st
	}
	return styles[Idle]
}

// MaxCaption is the longest caption, in characters, before it is shortened.
const MaxCaption = 42

// Caption shortens text to MaxCaption characters on a word boundary.
func Caption(text string) string {
	text = strings.Join(strings.Fields(text), " ")
	if utf8.RuneCountInString(text) <= MaxCaption {
		return text
	}
	r := []rune(text)[:MaxCaption-1]
	cut := string(r)
	if i := strings.LastIndex(cut, " "); i > MaxCaption/2 {
		cut = cut[:i]
	}
	return strings.TrimRight(cut, " ,.;:") + "…"
}

// ElementLabel resolves an accessibility element's label for captions.
type ElementLabel func(id int) (label string, ok bool)

// Describe returns a short, plain caption for a command, for example
// `Clicking “Send”`, `Typing`, `Opening example.com`. preview switches the
// verb to the conditional form used in dry runs: `Would click “Send”`.
// Typed text is never shown, because it may be private.
func Describe(cmd dsl.Command, label ElementLabel, preview bool) string {
	verb := func(now, would string) string {
		if preview {
			return would
		}
		return now
	}
	quoted := func(s string) string {
		s = strings.TrimSpace(s)
		if s == "" {
			return ""
		}
		return " “" + s + "”"
	}
	var out string
	switch cmd.Kind {
	case dsl.CmdClickElement:
		name := ""
		if label != nil {
			if l, ok := label(cmd.ElementID); ok {
				name = l
			}
		}
		out = verb("Clicking", "Would click") + quoted(name)
	case dsl.CmdClick:
		out = verb("Clicking", "Would click")
	case dsl.CmdDoubleClick:
		out = verb("Double-clicking", "Would double-click")
	case dsl.CmdRightClick:
		out = verb("Opening the menu", "Would open the menu")
	case dsl.CmdDrag:
		out = verb("Dragging", "Would drag")
	case dsl.CmdScroll:
		out = verb("Scrolling ", "Would scroll ") + cmd.Direction
	case dsl.CmdType:
		out = verb("Typing", "Would type")
	case dsl.CmdPress, dsl.CmdHold:
		out = verb("Pressing ", "Would press ") + prettyKeys(cmd.Keys)
	case dsl.CmdOpen:
		out = verb("Opening", "Would open") + quoted(cmd.Text)
	case dsl.CmdURL:
		host := cmd.Text
		if u, err := url.Parse(cmd.Text); err == nil && u.Host != "" {
			host = strings.TrimPrefix(u.Host, "www.")
		}
		out = verb("Opening ", "Would open ") + host
	case dsl.CmdWait:
		out = verb("Waiting", "Would wait")
	case dsl.CmdMove:
		out = verb("Moving", "Would move")
	case dsl.CmdPoint, dsl.CmdRect, dsl.CmdCircle, dsl.CmdArrow, dsl.CmdLabel:
		if strings.TrimSpace(cmd.Text) != "" {
			out = "Here: " + strings.TrimSpace(cmd.Text)
		} else {
			out = "Showing you"
		}
	case dsl.CmdSay:
		out = cmd.Text
	case dsl.CmdZoom:
		out = "Looking closer"
	case dsl.CmdAsk:
		out = "Question: " + cmd.Text
	case dsl.CmdRun:
		out = verb("Running a command", "Would run a command")
	case dsl.CmdRead:
		out = verb("Reading a file", "Would read a file")
	case dsl.CmdWrite:
		out = verb("Writing a file", "Would write a file")
	default:
		out = string(cmd.Kind)
	}
	return Caption(out)
}

// ErrorCaption turns an error into a short plain-words caption.
func ErrorCaption(err error) string {
	if err == nil {
		return ""
	}
	msg := err.Error()
	switch {
	case strings.Contains(msg, "not found"):
		return "Couldn't find that on screen"
	case strings.Contains(msg, "user denied"):
		return "Skipped: you said no"
	case strings.Contains(msg, "timed out"):
		return "No answer, so I didn't do it"
	case strings.Contains(msg, "blocked"):
		return "Blocked for safety"
	case strings.Contains(msg, "guide-only"):
		return "Guide mode never acts"
	}
	return Caption(fmt.Sprintf("Stopped: %s", msg))
}

func prettyKeys(chord string) string {
	parts := strings.Split(chord, "+")
	for i, p := range parts {
		switch strings.ToLower(p) {
		case "ctrl", "control":
			parts[i] = "Ctrl"
		case "alt":
			parts[i] = "Alt"
		case "shift":
			parts[i] = "Shift"
		case "cmd", "super", "win", "meta":
			parts[i] = "Win"
		case "return", "enter":
			parts[i] = "Enter"
		case "escape", "esc":
			parts[i] = "Esc"
		default:
			if len(p) == 1 {
				parts[i] = strings.ToUpper(p)
			} else if p != "" {
				parts[i] = strings.ToUpper(p[:1]) + p[1:]
			}
		}
	}
	return strings.Join(parts, "+")
}
