// Package decide is the Actilo fast decision lane. Small yes/no questions
// ("is this speech for me?", "is this step risky?") are answered here instead
// of by the planner model, so the planner only plans.
//
// Two backends exist:
//   - Local: a multilingual keyword heuristic with no network and no key.
//   - Model: any OpenAI-compatible chat endpoint, with a short timeout. On a
//     timeout, an HTTP error or a malformed reply it falls back to Local, and
//     a malformed risk reply fails closed (risky).
//
// The decision lane can only make the safety gate stricter, never laxer.
package decide

import (
	"context"
	"strings"
	"unicode"
)

// Verdict is one answer from the decision lane.
type Verdict struct {
	// Yes is the boolean answer.
	Yes bool `json:"yes"`
	// Score is in [0,1]; for Risk it is the risk level.
	Score float64 `json:"score"`
	// Reason is a short human-readable explanation.
	Reason string `json:"reason,omitempty"`
	// Source names the backend that answered ("local" or "model:<id>").
	Source string `json:"source"`
}

// Decider answers the fast questions.
type Decider interface {
	// Name identifies the backend.
	Name() string
	// AddressedToAgent reports whether an utterance is a request for the
	// agent rather than filler or talk to someone else.
	AddressedToAgent(ctx context.Context, utterance string) Verdict
	// Risk scores an action described in plain words (for example
	// `type "transfer 500 EUR"` or `click button "Delete account"`).
	Risk(ctx context.Context, action string) Verdict
}

// RiskThreshold is the score at or above which an action needs approval.
const RiskThreshold = 0.6

// Local is the offline heuristic decider.
type Local struct{}

// NewLocal returns the offline heuristic decider.
func NewLocal() Local { return Local{} }

// Name implements Decider.
func (Local) Name() string { return "local" }

var fillers = map[string]bool{
	"uh": true, "um": true, "hmm": true, "hm": true, "ok": true, "okay": true, "yeah": true,
	"yes": true, "no": true, "thanks": true, "thank": true, "you": true, "euh": true, "bon": true,
	"merci": true, "oui": true, "non": true, "ah": true, "oh": true, "mmm": true, "wait": true,
	"so": true, "well": true, "alors": true, "voilà": true, "voila": true, "right": true,
}

// AddressedToAgent implements Decider. Only pure filler is rejected, so a
// real steering note from the user is never dropped.
func (Local) AddressedToAgent(_ context.Context, utterance string) Verdict {
	words := strings.Fields(fold(utterance))
	if len(words) == 0 {
		return Verdict{Yes: false, Score: 0, Reason: "empty", Source: "local"}
	}
	for _, w := range words {
		w = strings.Trim(w, ".,!?;:…")
		if w != "" && !fillers[w] {
			return Verdict{Yes: true, Score: 0.9, Reason: "contains a request", Source: "local"}
		}
	}
	return Verdict{Yes: false, Score: 0.1, Reason: "filler only", Source: "local"}
}

// High-risk stems: money, irreversible deletion, sending, credentials and
// permissions. Matched on folded text (lower case, accents removed).
var highRisk = []string{
	// English
	"send", "submit", "pay", "payment", "purchase", "buy", "checkout", "place order", "order now",
	"transfer", "wire", "withdraw", "donate", "subscribe", "delete", "remove", "erase", "destroy",
	"wipe", "format", "uninstall", "unsubscribe", "close account", "deactivate", "publish", "post",
	"tweet", "deploy", "merge", "approve", "authorize", "grant", "allow access", "share with",
	"password", "passcode", "2fa", "otp", "verification code", "cvv", "credit card", "iban",
	"routing number", "seed phrase", "private key", "sign in", "log in", "accept terms", "agree",
	// French
	"envoyer", "envoie", "payer", "paiement", "acheter", "commander", "virement", "supprimer",
	"supprime", "effacer", "publier", "valider la commande", "mot de passe", "code de verification",
	"accepter", "autoriser", "partager",
	// Arabic
	"ارسل", "أرسل", "ادفع", "اشتر", "احذف", "حذف", "تحويل", "كلمة السر", "كلمة المرور",
}

var mediumRisk = []string{
	"save", "rename", "move", "overwrite", "replace", "install", "download", "upload", "close",
	"quit", "exit", "logout", "log out", "sign out", "enregistrer", "fermer", "quitter",
	"telecharger", "installer",
}

var backOut = []string{"cancel", "back", "close dialog", "not now", "no thanks", "annuler", "retour", "plus tard"}

// Risk implements Decider.
func (Local) Risk(_ context.Context, action string) Verdict {
	f := fold(action)
	if f == "" {
		return Verdict{Score: 0, Source: "local"}
	}
	for _, b := range backOut {
		if hasPhrase(f, b) && !anyPhrase(f, highRisk) {
			return Verdict{Yes: false, Score: 0.05, Reason: "backs out", Source: "local"}
		}
	}
	for _, w := range highRisk {
		if hasPhrase(f, fold(w)) {
			return Verdict{Yes: true, Score: 0.9, Reason: "mentions " + w, Source: "local"}
		}
	}
	for _, w := range mediumRisk {
		if hasPhrase(f, fold(w)) {
			return Verdict{Yes: false, Score: 0.4, Reason: "mentions " + w, Source: "local"}
		}
	}
	return Verdict{Yes: false, Score: 0.1, Source: "local"}
}

func anyPhrase(f string, list []string) bool {
	for _, w := range list {
		if hasPhrase(f, fold(w)) {
			return true
		}
	}
	return false
}

// hasPhrase reports whether phrase occurs in f on word boundaries.
func hasPhrase(f, phrase string) bool {
	if phrase == "" {
		return false
	}
	start := 0
	for {
		i := strings.Index(f[start:], phrase)
		if i < 0 {
			return false
		}
		i += start
		end := i + len(phrase)
		beforeOK := i == 0 || !isWordByte(f, i, true)
		afterOK := end >= len(f) || !isWordByte(f, end, false)
		if beforeOK && afterOK {
			return true
		}
		start = i + 1
		if start >= len(f) {
			return false
		}
	}
}

// isWordByte reports whether the rune just before (before=true) or at pos is
// a letter or digit.
func isWordByte(s string, pos int, before bool) bool {
	var r rune
	if before {
		rs := []rune(s[:pos])
		if len(rs) == 0 {
			return false
		}
		r = rs[len(rs)-1]
	} else {
		for _, x := range s[pos:] {
			r = x
			break
		}
	}
	return unicode.IsLetter(r) || unicode.IsDigit(r)
}

// accentFold maps common Latin accented letters to their base letter, so
// "Supprimé" and "supprime" compare equal without extra dependencies.
var accentFold = strings.NewReplacer(
	"à", "a", "á", "a", "â", "a", "ä", "a", "ã", "a", "å", "a",
	"ç", "c", "è", "e", "é", "e", "ê", "e", "ë", "e",
	"ì", "i", "í", "i", "î", "i", "ï", "i", "ñ", "n",
	"ò", "o", "ó", "o", "ô", "o", "ö", "o", "õ", "o",
	"ù", "u", "ú", "u", "û", "u", "ü", "u", "ý", "y", "ÿ", "y",
	"œ", "oe", "æ", "ae", "’", "'",
	// Arabic: drop the hamza seat variants so أرسل and ارسل compare equal.
	"أ", "ا", "إ", "ا", "آ", "ا",
)

// fold lower-cases, removes accents, drops zero-width characters and
// collapses whitespace.
func fold(s string) string {
	s = accentFold.Replace(strings.ToLower(strings.TrimSpace(s)))
	s = strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Mn, r) || r == '\u200b' || r == '\u200c' || r == '\u200d' || r == '\ufeff' {
			return -1
		}
		return r
	}, s)
	return strings.Join(strings.Fields(s), " ")
}
