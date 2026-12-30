package driver

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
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

func TestX11SaysThatControlsAreUnread(t *testing.T) {
	if runtime.GOOS == "linux" {
		t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path=/nonexistent")
	}
	x := NewX11Driver(":7")
	if _, err := x.Elements(context.Background(), true); !errors.Is(err, ErrControlsUnread) {
		t.Errorf("error = %v, want ErrControlsUnread", err)
	}
	x.trust = true
	if _, err := x.Elements(context.Background(), true); err != nil {
		t.Errorf("error on a trusted desktop = %v", err)
	}
}

func TestX11ErrorsDoNotRepeatTypedText(t *testing.T) {
	_, err := NewX11Driver(":7").run(context.Background(), "actilo-no-such-tool", "type", "my secret words")
	if err == nil || strings.Contains(err.Error(), "secret") {
		t.Errorf("error = %v", err)
	}
}
