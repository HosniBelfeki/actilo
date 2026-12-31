package driver

import (
	"reflect"
	"testing"
)

func TestChordKeysyms(t *testing.T) {
	for chord, want := range map[string][]int32{
		"Return":       {0xff0d},
		"ctrl+l":       {0xffe3, 'l'},
		"Ctrl+Shift+T": {0xffe3, 0xffe1, 't'},
		"cmd+space":    {0xffeb, ' '},
		"f1":           {0xffbe},
		"alt+F12":      {0xffe9, 0xffc9},
		"ctrl++":       {0xffe3, '+'},
		"+":            {'+'},
		"é":            {0xe9},
	} {
		if got, err := chordKeysyms(chord); err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("chordKeysyms(%q) = %#x, %v; want %#x", chord, got, err, want)
		}
	}
	for _, chord := range []string{"", " ", "ctrl+", "nonsense", "f99", "f1x"} {
		if got, err := chordKeysyms(chord); err == nil {
			t.Errorf("chordKeysyms(%q) = %#x, want an error", chord, got)
		}
	}
}
