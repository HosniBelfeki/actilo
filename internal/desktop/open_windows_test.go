package desktop

import (
	"testing"

	"github.com/HosniBelfeki/actilo/internal/update"
)

func TestPillOpensOnlyItsOwnPages(t *testing.T) {
	const pill = "http://127.0.0.1:18765/pill.html?x=1"
	for u, want := range map[string]bool{
		"http://127.0.0.1:18765/":          true, // the dashboard
		"http://127.0.0.1:18765/lens.html": true,
		update.PageURL:                     true,
		"http://127.0.0.1:187650/":         false,
		"http://127.0.0.1:18765.evil.com/": false,
		"https://example.com/":             false,
		"file:///C:/Windows/notepad.exe":   false,
	} {
		if got := mayOpen(pill, u); got != want {
			t.Errorf("mayOpen(%q) = %v", u, got)
		}
	}
	if mayOpen("", "http://127.0.0.1:18765/") {
		t.Error("opened a page without knowing its own address")
	}
}
