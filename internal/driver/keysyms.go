package driver

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Keysyms name keys and characters on Linux desktops, whatever the layout of
// the keyboard is.
const (
	keysymShift   = 0xffe1
	keysymControl = 0xffe3
	keysymAlt     = 0xffe9
	keysymSuper   = 0xffeb
	keysymReturn  = 0xff0d
	keysymTab     = 0xff09
)

var namedKeysyms = map[string]int32{
	"ctrl": keysymControl, "control": keysymControl, "shift": keysymShift,
	"alt": keysymAlt, "option": keysymAlt,
	"cmd": keysymSuper, "command": keysymSuper, "meta": keysymSuper, "super": keysymSuper, "win": keysymSuper,
	"enter": keysymReturn, "return": keysymReturn, "tab": keysymTab,
	"esc": 0xff1b, "escape": 0xff1b, "space": 0x20, "backspace": 0xff08,
	"delete": 0xffff, "del": 0xffff, "insert": 0xff63, "ins": 0xff63,
	"home": 0xff50, "end": 0xff57, "pageup": 0xff55, "page_up": 0xff55, "pgup": 0xff55,
	"pagedown": 0xff56, "page_down": 0xff56, "pgdn": 0xff56,
	"left": 0xff51, "up": 0xff52, "right": 0xff53, "down": 0xff54,
	"plus": '+', "minus": '-', "capslock": 0xffe5, "menu": 0xff67,
	"printscreen": 0xff61, "print": 0xff61,
}

// chordKeysyms turns "ctrl+shift+t" into keysyms, in the order to press them.
func chordKeysyms(chord string) ([]int32, error) {
	chord = strings.TrimSpace(chord)
	if chord == "+" {
		return []int32{'+'}, nil
	}
	if chord == "" {
		return nil, fmt.Errorf("no key was named")
	}
	parts := strings.Split(chord, "+")
	if n := len(parts); n > 2 && parts[n-1] == "" && parts[n-2] == "" { // "ctrl++"
		parts = append(parts[:n-2], "plus")
	}
	out := make([]int32, 0, len(parts))
	for _, part := range parts {
		name := strings.ToLower(strings.TrimSpace(part))
		var f int
		if sym, ok := namedKeysyms[name]; ok {
			out = append(out, sym)
		} else if n, _ := fmt.Sscanf(name, "f%d", &f); n == 1 && f >= 1 && f <= 24 && name == fmt.Sprintf("f%d", f) {
			out = append(out, int32(0xffbe+f-1))
		} else if r, size := utf8.DecodeRuneInString(name); size > 0 && size == len(name) && r != utf8.RuneError {
			out = append(out, runeKeysym(r))
		} else {
			return nil, fmt.Errorf("unknown key %q", part)
		}
	}
	return out, nil
}

// runeKeysym is the keysym that writes a character, or 0 for a control
// character that writes nothing.
func runeKeysym(r rune) int32 {
	switch {
	case r == '\n':
		return keysymReturn
	case r == '\t':
		return keysymTab
	case unicode.IsControl(r):
		return 0
	case r <= 0xff:
		return r
	default:
		return 0x01000000 | r
	}
}
