package driver

import (
	"strings"
	"unicode"
)

// windowsAppAliases maps common spoken or typed app names (English, French,
// Arabic) to a Windows launch target. Built-in Store apps such as Camera have
// no .exe, so they open through their registered protocol. Only targets from
// this table are launched as protocols; model text never is.
var windowsAppAliases = map[string]string{
	"camera": "microsoft.windows.camera:", "camera app": "microsoft.windows.camera:", "webcam": "microsoft.windows.camera:",
	"caméra": "microsoft.windows.camera:", "la caméra": "microsoft.windows.camera:", "الكاميرا": "microsoft.windows.camera:", "كاميرا": "microsoft.windows.camera:",
	"calculator": "calculator:", "calculatrice": "calculator:", "calc": "calculator:", "الحاسبة": "calculator:", "آلة حاسبة": "calculator:",
	"settings": "ms-settings:", "paramètres": "ms-settings:", "parametres": "ms-settings:", "الإعدادات": "ms-settings:", "windows settings": "ms-settings:",
	"photos": "ms-photos:", "photo": "ms-photos:", "الصور": "ms-photos:",
	"clock": "ms-clock:", "alarms": "ms-clock:", "alarm": "ms-clock:", "timer": "ms-clock:", "horloge": "ms-clock:", "réveil": "ms-clock:", "minuteur": "ms-clock:",
	"store": "ms-windows-store:", "microsoft store": "ms-windows-store:",
	"mail": "outlookmail:", "calendar": "outlookcal:", "calendrier": "outlookcal:",
	"maps": "bingmaps:", "cartes": "bingmaps:",
	"snipping tool": "ms-screenclip:", "screenshot": "ms-screenclip:", "capture d'écran": "ms-screenclip:",
	"edge": "microsoft-edge:", "microsoft edge": "microsoft-edge:",
	"weather": "bingweather:", "météo": "bingweather:",
	"notepad": "notepad.exe", "bloc-notes": "notepad.exe", "bloc notes": "notepad.exe", "المفكرة": "notepad.exe",
	"paint":         "mspaint.exe",
	"file explorer": "explorer.exe", "explorer": "explorer.exe", "files": "explorer.exe", "explorateur": "explorer.exe", "explorateur de fichiers": "explorer.exe",
	"terminal": "wt.exe", "windows terminal": "wt.exe", "command prompt": "cmd.exe", "cmd": "cmd.exe", "powershell": "powershell.exe",
	"task manager": "taskmgr.exe", "gestionnaire des tâches": "taskmgr.exe",
	"control panel": "control.exe", "panneau de configuration": "control.exe",
}

// normalizeAppName lower-cases, trims articles and the words "app" or
// "application", and collapses spaces.
func normalizeAppName(name string) string {
	n := strings.ToLower(strings.TrimSpace(name))
	n = strings.Trim(n, "\"'“”«».!? ")
	for _, p := range []string{"the ", "l'", "la ", "le ", "les ", "my ", "mon ", "ma "} {
		n = strings.TrimPrefix(n, p)
	}
	for _, s := range []string{" application", " app", " apps"} {
		n = strings.TrimSuffix(n, s)
	}
	for _, p := range []string{"application ", "app "} {
		n = strings.TrimPrefix(n, p)
	}
	return strings.Join(strings.Fields(n), " ")
}

// aliasFor returns the built-in launch target for a known app name.
func aliasFor(name string) (string, bool) {
	t, ok := windowsAppAliases[normalizeAppName(name)]
	return t, ok
}

// startApp is one entry of the Windows Start menu (Get-StartApps).
type startApp struct {
	Name  string `json:"Name"`
	AppID string `json:"AppID"`
}

// matchStartApp finds the best Start menu entry for name: an exact name,
// then a name that starts with it, then one that contains it as a word.
// It returns false when nothing matches or the match is ambiguous.
func matchStartApp(apps []startApp, name string) (startApp, bool) {
	want := normalizeAppName(name)
	if want == "" {
		return startApp{}, false
	}
	var prefix, contains []startApp
	for _, a := range apps {
		n := normalizeAppName(a.Name)
		switch {
		case n == want:
			return a, true
		case strings.HasPrefix(n, want+" ") || strings.HasPrefix(n, want):
			prefix = append(prefix, a)
		case containsWord(n, want):
			contains = append(contains, a)
		}
	}
	if len(prefix) > 0 {
		return shortest(prefix), true
	}
	if len(contains) == 1 {
		return contains[0], true
	}
	return startApp{}, false
}

func shortest(list []startApp) startApp {
	best := list[0]
	for _, a := range list[1:] {
		if len(a.Name) < len(best.Name) {
			best = a
		}
	}
	return best
}

func containsWord(hay, word string) bool {
	i := strings.Index(hay, word)
	for i >= 0 {
		before := i == 0 || !isLetterOrDigit(rune(hay[i-1]))
		end := i + len(word)
		after := end >= len(hay) || !isLetterOrDigit(rune(hay[end]))
		if before && after {
			return true
		}
		next := strings.Index(hay[i+1:], word)
		if next < 0 {
			return false
		}
		i += next + 1
	}
	return false
}

func isLetterOrDigit(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }

// looksLikeURIScheme reports whether s starts with a URI scheme ("ms-msdt:",
// "file:"). A one-letter drive ("C:\") is not a scheme.
func looksLikeURIScheme(s string) bool {
	s = strings.TrimSpace(s)
	i := strings.Index(s, ":")
	if i < 2 {
		return false
	}
	for j, r := range s[:i] {
		ok := (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (j > 0 && ((r >= '0' && r <= '9') || r == '+' || r == '-' || r == '.'))
		if !ok {
			return false
		}
	}
	return true
}
