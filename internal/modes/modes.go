// Package modes defines the four Actilo interaction modes and what each one
// is allowed to do on the real desktop.
//
//   - drive:      the agent moves the pointer, clicks and types (default).
//   - background: the agent acts, then puts your pointer back where it was,
//     and skips pointer-only moves, so you keep working.
//   - guide:      the agent explains, points and draws. It never acts.
//   - dry-run:    the agent plans on your real screen and shows where it would
//     act. Nothing is clicked or typed.
package modes

import "strings"

// Mode is one of the Actilo interaction modes.
type Mode string

const (
	Drive      Mode = "drive"
	Background Mode = "background"
	Guide      Mode = "guide"
	DryRun     Mode = "dry-run"
)

// Default is the mode used when none is configured.
const Default = Drive

// All lists every mode in display order.
func All() []Mode { return []Mode{Drive, Background, Guide, DryRun} }

// Parse normalizes a user or API supplied mode name. It accepts the legacy
// "act" name as an alias for Drive. ok is false for unknown names.
func Parse(s string) (Mode, bool) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "drive", "act", "acting":
		return Drive, true
	case "background", "bg":
		return Background, true
	case "guide", "guide-only", "explain":
		return Guide, true
	case "dry-run", "dryrun", "dry_run", "preview", "plan":
		return DryRun, true
	default:
		return "", false
	}
}

// MustParse returns the parsed mode, or Default for unknown names.
func MustParse(s string) Mode {
	if m, ok := Parse(s); ok {
		return m
	}
	return Default
}

// Acts reports whether the mode may send real input (clicks, keys, typing)
// to the desktop.
func (m Mode) Acts() bool { return m == Drive || m == Background }

// Simulates reports whether mutating commands are shown but not executed.
func (m Mode) Simulates() bool { return m == DryRun }

// RestoresPointer reports whether the pointer is returned to the user's
// position after each pointer action.
func (m Mode) RestoresPointer() bool { return m == Background }

// Label returns a short human-readable name.
func (m Mode) Label() string {
	switch m {
	case Drive:
		return "Drive"
	case Background:
		return "Background"
	case Guide:
		return "Guide"
	case DryRun:
		return "Dry run"
	default:
		return string(m)
	}
}

// PromptHint is the line added to the model observation for this mode.
// It is empty for Drive, which needs no extra instruction.
func (m Mode) PromptHint() string {
	switch m {
	case Guide:
		return "INTERACTION_MODE: GUIDE_ONLY (Use point/rect/circle/arrow/label/say ONLY. Do NOT click, type, press, drag, scroll, or open apps.)"
	case DryRun:
		return "INTERACTION_MODE: DRY_RUN (Plan the real steps. They are shown to the user and not executed.)"
	case Background:
		return "INTERACTION_MODE: BACKGROUND (Prefer click_element and keyboard commands. Avoid pointer-only moves; the user keeps the pointer.)"
	default:
		return ""
	}
}
