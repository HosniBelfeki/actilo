package dsl

import (
	"slices"
	"testing"
)

func TestSplitGlued(t *testing.T) {
	for line, want := range map[string][]string{
		"say I’ll calculate it in Calculator.open Calculator": {"say I’ll calculate it in Calculator.", "open Calculator"},
		"say Found it!click 500,300":                          {"say Found it!", "click 500,300"},
		"say Ready.done Saved as a PDF":                       {"say Ready.", "done Saved as a PDF"},
		// These stay as they are.
		"say I will open Calculator. Then I type": nil,
		"say See file.open for the details":       {"say See file.", "open for the details"},
		"say The site is example.click today":     nil,
		"say Look at notes.run rm -rf ~":          nil, // never makes a command line out of a sentence
		"type Hello.open Calculator":              nil,
		"open Calculator":                         nil,
		"say":                                     nil,
		"":                                        nil,
	} {
		if want == nil {
			want = []string{line}
		}
		if got := SplitGlued(line); !slices.Equal(got, want) {
			t.Errorf("SplitGlued(%q) = %q, want %q", line, got, want)
		}
	}
}
