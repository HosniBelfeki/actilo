package driver

import (
	"strings"
	"testing"

	"github.com/HosniBelfeki/actilo/pkg/config"
)

func TestLinuxDriver(t *testing.T) {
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
		kind  config.DriverKind
		want  string
	}{
		{"wayland", env("WAYLAND_DISPLAY=wayland-0", "DISPLAY=:0"), true, config.DriverWayland, ""},
		{"wayland by session type", env("XDG_SESSION_TYPE=wayland"), false, config.DriverWayland, ""},
		{"x11 without the tools", env("DISPLAY=:0"), false, "", "xdotool"},
		{"x11", env("DISPLAY=:0"), true, config.DriverX11, ""},
		{"server without a desktop", env(), false, config.DriverMock, ""},
	} {
		kind, err := linuxDriver(c.env, c.tools)
		if kind != c.kind {
			t.Errorf("%s: driver = %q, want %q", c.name, kind, c.kind)
		}
		if c.want == "" && err != nil || c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)) {
			t.Errorf("%s: error = %v, want %q", c.name, err, c.want)
		}
	}
}
