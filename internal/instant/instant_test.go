package instant

import (
	"strings"
	"testing"
)

func TestMatchShortcuts(t *testing.T) {
	cases := map[string]string{
		"scroll down":             "scroll down 5",
		"Please scroll up a bit":  "scroll up 3",
		"scroll down 8 times":     "scroll down 8",
		"défile vers":             "",
		"new tab":                 "press ctrl+t",
		"Go back.":                "press alt+Left",
		"nouvel onglet":           "press ctrl+t",
		"press ctrl+shift+p":      "press ctrl+shift+p",
		"go to example.com":       "url https://example.com",
		"open https://go.dev/doc": "url https://go.dev/doc",
		"open calculator":         "open calculator",
		"ouvre la calculatrice":   "open calculatrice",
		`type "hello world"`:      "type hello world",
		"page down":               "press Page_Down",
		"scroll to bottom please": "press ctrl+End",
		`find "pricing"`:          "press ctrl+f",
	}
	for in, want := range cases {
		p, ok := Match(in)
		if want == "" {
			if ok {
				t.Fatalf("%q should not match, got %+v", in, p)
			}
			continue
		}
		if !ok {
			t.Fatalf("%q should match", in)
		}
		if p.Lines[0] != want {
			t.Fatalf("%q -> %q, want %q", in, p.Lines[0], want)
		}
		if _, err := p.Commands(); err != nil {
			t.Fatalf("%q produced unparsable DSL: %v", in, err)
		}
	}
}

func TestMultiPartRequestsGoToTheModel(t *testing.T) {
	for _, in := range []string{
		"open calculator and compute 42 * 19",
		"open slack then message the team",
		"send the report to my manager",
		"scroll down and click the second result",
		"",
	} {
		if p, ok := Match(in); ok {
			t.Fatalf("%q should go to the model, got %s", in, strings.Join(p.Lines, "; "))
		}
	}
}
