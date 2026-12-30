package driver

import (
	"strings"
	"testing"
)

func TestLinuxDesktopSaysWhatIsMissing(t *testing.T) {
	env := func(vars ...string) func(string) string {
		return func(k string) string {
			for _, v := range vars {
				if name, value, _ := strings.Cut(v, "="); name == k {
					return value
				}
			}
			return ""
		}
	}
	for _, c := range []struct {
		name  string
		env   func(string) string
		tools bool
		want  string
	}{
		{"wayland", env("WAYLAND_DISPLAY=wayland-0", "DISPLAY=:0"), true, "Wayland"},
		{"wayland by session type", env("XDG_SESSION_TYPE=wayland"), true, "Wayland"},
		{"x11 without the tools", env("DISPLAY=:0"), false, "xdotool"},
		{"x11", env("DISPLAY=:0"), true, ""},
		{"server without a desktop", env(), false, ""},
	} {
		err := linuxDesktop(c.env, c.tools)
		if c.want == "" && err != nil || c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)) {
			t.Errorf("%s: error = %v, want %q", c.name, err, c.want)
		}
	}
}
