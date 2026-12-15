package companion

import (
	"errors"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/HosniBelfeki/actilo/internal/dsl"
)

func TestDescribe(t *testing.T) {
	label := func(id int) (string, bool) { return "Send", id == 6 }
	cases := []struct {
		line    string
		preview bool
		want    string
	}{
		{"click_element 6", false, "Clicking “Send”"},
		{"click_element 6", true, "Would click “Send”"},
		{"click_element 9", false, "Clicking"},
		{"type my secret password", false, "Typing"},
		{"press ctrl+s", false, "Pressing Ctrl+S"},
		{"scroll down 3", true, "Would scroll down"},
		{"url https://www.example.com/a", false, "Opening example.com"},
		{"open calculator", false, "Opening “calculator”"},
		{"point 100,100 : Export button", false, "Here: Export button"},
	}
	for _, c := range cases {
		cmd, err := dsl.ParseLine(c.line)
		if err != nil {
			t.Fatal(err)
		}
		if got := Describe(cmd, label, c.preview); got != c.want {
			t.Fatalf("Describe(%q, preview=%v) = %q, want %q", c.line, c.preview, got, c.want)
		}
	}
}

func TestTypedTextIsNeverShown(t *testing.T) {
	cmd, _ := dsl.ParseLine("type hunter2-secret")
	if strings.Contains(Describe(cmd, nil, false), "hunter2") {
		t.Fatal("typed text leaked into the caption")
	}
}

func TestCaptionShortens(t *testing.T) {
	c := Caption(strings.Repeat("word ", 30))
	if utf8.RuneCountInString(c) > MaxCaption || !strings.HasSuffix(c, "…") {
		t.Fatalf("bad caption %q", c)
	}
}

func TestStylesComplete(t *testing.T) {
	for _, s := range All() {
		st := StyleOf(s)
		if st.Color == "" || st.Glyph == "" || st.Name == "" {
			t.Fatalf("incomplete style for %s", s)
		}
	}
	if ErrorCaption(errors.New("element 4 not found")) != "Couldn't find that on screen" {
		t.Fatal("unexpected error caption")
	}
}
