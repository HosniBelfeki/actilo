package driver

import (
	"os"
	"path/filepath"
	"testing"
)

func TestX11OpenRefusesArguments(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if got, err := x11Program(" " + exe + " "); err != nil || filepath.Base(got) != filepath.Base(exe) {
		t.Errorf("x11Program(%q) = %q, %v", exe, got, err)
	}
	for _, target := range []string{"", "  ", exe + " -test.list", "sh -c id"} {
		if got, err := x11Program(target); err == nil {
			t.Errorf("x11Program(%q) = %q, want an error", target, got)
		}
	}
}
