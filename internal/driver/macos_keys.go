package driver

import (
	"fmt"
	"strings"
)

// macAppAliases maps common spoken or typed app names (English, French,
// Arabic) to the name `open -a` expects on macOS. Names that are not here are
// passed to `open -a` as they are, so any installed app still opens by name.
var macAppAliases = map[string]string{
	"calculator": "Calculator", "calculatrice": "Calculator", "calc": "Calculator", "الحاسبة": "Calculator", "آلة حاسبة": "Calculator",
	"settings": "System Settings", "system settings": "System Settings", "system preferences": "System Settings", "paramètres": "System Settings", "parametres": "System Settings", "réglages": "System Settings", "الإعدادات": "System Settings",
	"camera": "Photo Booth", "webcam": "Photo Booth", "caméra": "Photo Booth", "photo booth": "Photo Booth", "الكاميرا": "Photo Booth",
	"photos": "Photos", "photo": "Photos", "الصور": "Photos",
	"clock": "Clock", "alarm": "Clock", "alarms": "Clock", "timer": "Clock", "horloge": "Clock", "réveil": "Clock", "minuteur": "Clock",
	"store": "App Store", "app store": "App Store",
	"mail": "Mail", "calendar": "Calendar", "calendrier": "Calendar",
	"maps": "Maps", "cartes": "Maps", "plans": "Maps",
	"notes": "Notes", "reminders": "Reminders", "rappels": "Reminders",
	"messages": "Messages", "facetime": "FaceTime", "music": "Music", "musique": "Music",
	"safari": "Safari", "browser": "Safari", "navigateur": "Safari",
	"chrome": "Google Chrome", "google chrome": "Google Chrome", "firefox": "Firefox", "edge": "Microsoft Edge",
	"weather": "Weather", "météo": "Weather",
	"notepad": "TextEdit", "textedit": "TextEdit", "bloc-notes": "TextEdit", "bloc notes": "TextEdit", "المفكرة": "TextEdit",
	"preview": "Preview", "aperçu": "Preview",
	"screenshot": "Screenshot", "snipping tool": "Screenshot", "capture d'écran": "Screenshot",
	"finder": "Finder", "file explorer": "Finder", "explorer": "Finder", "files": "Finder", "explorateur": "Finder", "explorateur de fichiers": "Finder",
	"terminal": "Terminal", "iterm": "iTerm", "iterm2": "iTerm",
	"task manager": "Activity Monitor", "activity monitor": "Activity Monitor", "gestionnaire des tâches": "Activity Monitor", "moniteur d'activité": "Activity Monitor",
	"control panel": "System Settings", "panneau de configuration": "System Settings",
}

// macAppName returns the app name to give `open -a`.
func macAppName(name string) string {
	if t, ok := macAppAliases[normalizeAppName(name)]; ok {
		return t
	}
	return strings.Trim(strings.TrimSpace(name), "\"'“”«»")
}

// macKeyCodes are macOS virtual key codes (kVK_*) for keys that have no
// printable character. They do not depend on the keyboard layout.
var macKeyCodes = map[string]int{
	"return": 36, "enter": 36, "tab": 48, "space": 49, "backspace": 51, "delete": 51,
	"escape": 53, "esc": 53, "forwarddelete": 117, "del": 117,
	"home": 115, "end": 119, "pageup": 116, "page_up": 116, "prior": 116, "pagedown": 121, "page_down": 121, "next": 121,
	"left": 123, "right": 124, "down": 125, "up": 126,
	"f1": 122, "f2": 120, "f3": 99, "f4": 118, "f5": 96, "f6": 97, "f7": 98, "f8": 100,
	"f9": 101, "f10": 109, "f11": 103, "f12": 111,
	// Modifiers, for hold and release.
	"cmd": 55, "shift": 56, "capslock": 57, "alt": 58, "ctrl": 59, "fn": 63,
}

// macModifiers maps chord modifier names to System Events "using" names.
var macModifiers = map[string]string{
	"cmd": "command down", "command": "command down", "meta": "command down", "super": "command down", "win": "command down",
	"ctrl": "control down", "control": "control down",
	"alt": "option down", "option": "option down", "opt": "option down",
	"shift": "shift down",
}

// macEventFlags are the CGEventFlags bits for each modifier key.
var macEventFlags = map[string]int{
	"cmd": 0x100000, "shift": 0x20000, "alt": 0x80000, "ctrl": 0x40000, "fn": 0x800000,
}

// macChord is a parsed key chord: System Events modifier names, and either a
// printable character (typed through the active layout) or a key code.
type macChord struct {
	Using   []string
	Char    string
	KeyCode int
}

// parseMacChord turns "cmd+shift+t", "ctrl+l", "Return" or "alt+Tab" into a
// macChord. A one-character key is sent as that character, so the chord
// stays right on AZERTY and other layouts (a raw key code for "a" would be
// "q" on AZERTY, and cmd+q quits the app).
func parseMacChord(chord string) (macChord, error) {
	parts := strings.Split(strings.TrimSpace(chord), "+")
	if len(parts) == 0 || strings.TrimSpace(chord) == "" {
		return macChord{}, fmt.Errorf("empty key")
	}
	// "ctrl++" means the plus key.
	if strings.HasSuffix(chord, "++") {
		parts = append(parts[:len(parts)-2], "+")
	}
	var c macChord
	seen := map[string]bool{}
	for _, p := range parts[:len(parts)-1] {
		m, ok := macModifiers[strings.ToLower(strings.TrimSpace(p))]
		if !ok {
			return macChord{}, fmt.Errorf("unknown modifier %q", p)
		}
		if !seen[m] {
			seen[m] = true
			c.Using = append(c.Using, m)
		}
	}
	key := strings.TrimSpace(parts[len(parts)-1])
	if key == "" {
		key = " "
	}
	lower := strings.ToLower(strings.ReplaceAll(key, " ", ""))
	if code, ok := macKeyCodes[lower]; ok && len([]rune(key)) > 1 {
		c.KeyCode = code
		return c, nil
	}
	if len([]rune(key)) == 1 {
		if key == " " {
			c.KeyCode = 49
			return c, nil
		}
		// Shortcuts use the lower-case letter; shift is a separate modifier.
		c.Char = strings.ToLower(key)
		return c, nil
	}
	return macChord{}, fmt.Errorf("unknown key %q", key)
}

// macHoldKey returns the key code and event flag for a key held with HoldKey.
func macHoldKey(key string) (code, flag int, err error) {
	k := strings.ToLower(strings.TrimSpace(key))
	switch k {
	case "command", "meta", "super", "win":
		k = "cmd"
	case "control":
		k = "ctrl"
	case "option", "opt":
		k = "alt"
	}
	code, ok := macKeyCodes[k]
	if !ok {
		return 0, 0, fmt.Errorf("cannot hold %q on macOS (hold a modifier or a named key)", key)
	}
	return code, macEventFlags[k], nil
}

// macButton maps a button name to the CGMouseButton number and the
// down, up and dragged CGEventType values.
func macButton(b string) (button, down, up, dragged int) {
	switch strings.ToLower(strings.TrimSpace(b)) {
	case "right":
		return 1, 3, 4, 7
	case "middle":
		return 2, 25, 26, 27
	default:
		return 0, 1, 2, 6
	}
}
