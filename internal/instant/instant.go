// Package instant answers simple, unambiguous requests ("scroll down",
// "new tab", "go to example.com") locally, with no model call. A match turns
// the request into ordinary DSL commands, so the safety gate and the active
// mode still apply to every step.
//
// Matching is deliberately strict: the whole request must match one pattern.
// Anything longer or vaguer goes to the model.
package instant

import (
	"regexp"
	"strings"

	"github.com/HosniBelfeki/actilo/internal/dsl"
)

// Plan is the local answer to a request.
type Plan struct {
	// Intent names the matched shortcut, for traces and the HUD.
	Intent string `json:"intent"`
	// Lines are DSL commands, executed in order.
	Lines []string `json:"lines"`
	// Summary is the done message shown to the user.
	Summary string `json:"summary"`
}

// Commands parses the plan lines into DSL commands.
func (p Plan) Commands() ([]dsl.Command, error) {
	return dsl.ParseBatch(strings.Join(p.Lines, "\n"))
}

type keyShortcut struct {
	intent  string
	phrases []string
	lines   []string
	summary string
}

// Keyboard shortcuts use the common Windows and Linux chords, which the
// Actilo X11 and Windows drivers understand.
var keyShortcuts = []keyShortcut{
	{"back", []string{"go back", "back", "previous page", "retour", "page précédente", "reviens en arrière"}, []string{"press alt+Left"}, "Went back"},
	{"forward", []string{"go forward", "forward", "next page", "page suivante", "avance"}, []string{"press alt+Right"}, "Went forward"},
	{"reload", []string{"reload", "refresh", "reload the page", "refresh the page", "actualise", "recharge la page", "rafraîchis"}, []string{"press F5"}, "Reloaded"},
	{"new_tab", []string{"new tab", "open a new tab", "open new tab", "nouvel onglet", "ouvre un nouvel onglet"}, []string{"press ctrl+t"}, "Opened a new tab"},
	{"close_tab", []string{"close tab", "close this tab", "close the tab", "ferme l'onglet", "ferme cet onglet"}, []string{"press ctrl+w"}, "Closed the tab"},
	{"reopen_tab", []string{"reopen closed tab", "reopen the closed tab", "rouvre l'onglet"}, []string{"press ctrl+shift+t"}, "Reopened the last tab"},
	{"next_tab", []string{"next tab", "onglet suivant"}, []string{"press ctrl+Tab"}, "Switched to the next tab"},
	{"prev_tab", []string{"previous tab", "onglet précédent"}, []string{"press ctrl+shift+Tab"}, "Switched to the previous tab"},
	{"copy", []string{"copy", "copy that", "copy this", "copie", "copier"}, []string{"press ctrl+c"}, "Copied"},
	{"paste", []string{"paste", "paste it", "colle", "coller"}, []string{"press ctrl+v"}, "Pasted"},
	{"cut", []string{"cut", "couper", "coupe"}, []string{"press ctrl+x"}, "Cut"},
	{"undo", []string{"undo", "undo that", "annule", "annuler"}, []string{"press ctrl+z"}, "Undid the last change"},
	{"redo", []string{"redo", "rétablir", "refais"}, []string{"press ctrl+y"}, "Redid the last change"},
	{"select_all", []string{"select all", "select everything", "tout sélectionner", "sélectionne tout"}, []string{"press ctrl+a"}, "Selected everything"},
	{"save", []string{"save", "save it", "save the file", "enregistre", "sauvegarde"}, []string{"press ctrl+s"}, "Saved"},
	{"zoom_in", []string{"zoom in", "agrandis", "zoome"}, []string{"press ctrl+plus"}, "Zoomed in"},
	{"zoom_out", []string{"zoom out", "dézoome", "réduis"}, []string{"press ctrl+minus"}, "Zoomed out"},
	{"zoom_reset", []string{"reset zoom", "actual size", "zoom normal"}, []string{"press ctrl+0"}, "Reset the zoom"},
	{"top", []string{"scroll to top", "go to top", "to the top", "tout en haut", "remonte en haut"}, []string{"press ctrl+Home"}, "Scrolled to the top"},
	{"bottom", []string{"scroll to bottom", "go to bottom", "to the bottom", "tout en bas", "descends en bas"}, []string{"press ctrl+End"}, "Scrolled to the bottom"},
	{"address_bar", []string{"focus address bar", "address bar", "barre d'adresse"}, []string{"press ctrl+l"}, "Focused the address bar"},
	{"escape", []string{"escape", "cancel", "close the dialog", "close dialog", "échap"}, []string{"press Escape"}, "Pressed Escape"},
	{"quit_actilo", []string{"quit actilo", "close actilo", "exit actilo", "stop actilo", "ferme actilo", "quitte actilo", "quitter actilo", "arrête actilo", "سكر actilo", "اغلق actilo"}, []string{"quit"}, "Closing Actilo"},
	{"enter", []string{"enter", "press enter", "hit enter", "submit search", "entrée", "valide"}, []string{"press Return"}, "Pressed Enter"},
}

var (
	politeRe    = regexp.MustCompile(`(?i)^(please|pls|can you|could you|stp|s'il te plaît|s'il vous plaît|hey actilo|actilo)[,\s]+`)
	trailRe     = regexp.MustCompile(`(?i)[,\s]+(please|pls|stp|s'il te plaît|s'il vous plaît|thanks|merci)$`)
	scrollRe    = regexp.MustCompile(`(?i)^(?:scroll|défile|defile|descends|monte)\s*(up|down|left|right|haut|bas|gauche|droite)?\s*(a bit|a little|a lot|un peu|beaucoup|(\d{1,2})\s*(?:times|fois)?)?$`)
	pageRe      = regexp.MustCompile(`(?i)^(page\s+(up|down))$`)
	pressRe     = regexp.MustCompile(`(?i)^(?:press|hit|appuie sur|tape la touche)\s+([a-z0-9+]{1,24})$`)
	typeRe      = regexp.MustCompile(`(?i)^(?:type|write|écris|tape)\s+["“](.{1,400})["”]$`)
	goToURLRe   = regexp.MustCompile(`(?i)^(?:go to|open|visit|navigate to|va sur|ouvre|aller sur|افتح)\s+((?:https?://)?(?:[a-z0-9](?:[a-z0-9\-]{0,61}[a-z0-9])?\.)+[a-z]{2,24}(?:/[^\s]*)?)$`)
	openAppRe   = regexp.MustCompile(`(?i)^(?:open|launch|start|ouvre|lance|démarre|افتح)\s+(?:the\s+|l'|le\s+|la\s+)?([\p{L}0-9][\p{L}0-9 .\-]{0,30})(?:\s+app)?$`)
	findInPgRe  = regexp.MustCompile(`(?i)^(?:find|search the page for|cherche dans la page)\s+["“](.{1,120})["”]$`)
	appStopword = regexp.MustCompile(`(?i)\b(and|then|et|puis|with|avec|to|for|pour|on|sur|in|dans)\b`)
)

// Match returns a local plan for request, or ok=false when the request
// should go to the model.
func Match(request string) (Plan, bool) {
	q := normalize(request)
	if q == "" {
		return Plan{}, false
	}
	lower := strings.ToLower(q)

	for _, ks := range keyShortcuts {
		for _, p := range ks.phrases {
			if lower == p {
				return Plan{Intent: ks.intent, Lines: append([]string(nil), ks.lines...), Summary: ks.summary}, true
			}
		}
	}

	if m := pageRe.FindStringSubmatch(lower); m != nil {
		key := "Page_Down"
		if strings.EqualFold(m[2], "up") {
			key = "Page_Up"
		}
		return Plan{Intent: "page_" + strings.ToLower(m[2]), Lines: []string{"press " + key}, Summary: "Paged " + strings.ToLower(m[2])}, true
	}

	if m := scrollRe.FindStringSubmatch(lower); m != nil {
		dir := translateDir(m[1])
		if dir == "" {
			dir = "down"
		}
		n := 5
		switch strings.ToLower(m[2]) {
		case "a bit", "a little", "un peu":
			n = 3
		case "a lot", "beaucoup":
			n = 12
		}
		if m[3] != "" {
			n = atoiSmall(m[3])
		}
		if n <= 0 {
			n = 5
		}
		return Plan{Intent: "scroll", Lines: []string{"scroll " + dir + " " + itoa(n)}, Summary: "Scrolled " + dir}, true
	}

	if m := pressRe.FindStringSubmatch(q); m != nil {
		return Plan{Intent: "press", Lines: []string{"press " + m[1]}, Summary: "Pressed " + m[1]}, true
	}

	if m := typeRe.FindStringSubmatch(q); m != nil {
		return Plan{Intent: "type", Lines: []string{"type " + m[1]}, Summary: "Typed the text"}, true
	}

	if m := findInPgRe.FindStringSubmatch(q); m != nil {
		return Plan{Intent: "find_in_page", Lines: []string{"press ctrl+f", "wait 150", "type " + m[1], "press Return"}, Summary: "Searched the page"}, true
	}

	if m := goToURLRe.FindStringSubmatch(q); m != nil {
		target := m[1]
		if !strings.HasPrefix(strings.ToLower(target), "http://") && !strings.HasPrefix(strings.ToLower(target), "https://") {
			target = "https://" + target
		}
		return Plan{Intent: "open_url", Lines: []string{"url " + target}, Summary: "Opened " + target}, true
	}

	if m := openAppRe.FindStringSubmatch(q); m != nil {
		app := strings.TrimSpace(m[1])
		if app != "" && !appStopword.MatchString(app) && len(strings.Fields(app)) <= 3 {
			return Plan{Intent: "open_app", Lines: []string{"open " + app}, Summary: "Opened " + app}, true
		}
	}

	return Plan{}, false
}

func normalize(s string) string {
	s = strings.TrimSpace(s)
	s = strings.TrimRight(s, ".!?。")
	for i := 0; i < 2; i++ {
		s = politeRe.ReplaceAllString(s, "")
		s = trailRe.ReplaceAllString(s, "")
	}
	return strings.TrimSpace(strings.Join(strings.Fields(s), " "))
}

func translateDir(s string) string {
	switch strings.ToLower(s) {
	case "up", "haut":
		return "up"
	case "down", "bas":
		return "down"
	case "left", "gauche":
		return "left"
	case "right", "droite":
		return "right"
	default:
		return ""
	}
}

func atoiSmall(s string) int {
	n := 0
	for _, r := range s {
		if r < '0' || r > '9' {
			return 0
		}
		n = n*10 + int(r-'0')
	}
	if n > 50 {
		n = 50
	}
	return n
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [8]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}
