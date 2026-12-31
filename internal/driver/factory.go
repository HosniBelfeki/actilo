package driver

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"

	"github.com/HosniBelfeki/actilo/pkg/config"
)

// linuxDriver picks the driver for a Linux desktop: Wayland first, then X11. A
// desktop that Actilo cannot use is an error that says why, because the demo
// desktop would look as if Actilo worked. Only without any desktop, as on a
// server, is the demo used.
func linuxDriver(env func(string) string, x11Tools bool) (config.DriverKind, error) {
	if env("WAYLAND_DISPLAY") != "" || strings.EqualFold(env("XDG_SESSION_TYPE"), "wayland") {
		return config.DriverWayland, nil
	}
	if x11Tools {
		return config.DriverX11, nil
	}
	if env("DISPLAY") != "" || env("ACTILO_DISPLAY") != "" {
		return "", errors.New("Actilo needs xdotool and scrot on this desktop. Install them, for example with: sudo apt install xdotool scrot xclip")
	}
	return config.DriverMock, nil
}

// NewDriver instantiates the requested desktop driver or auto-detects
// Windows, macOS, Wayland or X11, and falls back to the mock desktop.
func NewDriver(cfg config.Config) (DesktopDriver, error) {
	switch cfg.Driver {
	case config.DriverMock:
		return NewMockDriver(), nil
	case config.DriverWindows:
		if runtime.GOOS != "windows" {
			return nil, fmt.Errorf("windows driver requested on %s", runtime.GOOS)
		}
		return NewWindowsDriver(), nil
	case config.DriverMacOS:
		if !MacAvailable() {
			return nil, fmt.Errorf("macos driver requested on %s (it needs macOS with screencapture and osascript)", runtime.GOOS)
		}
		return NewMacDriver(), nil
	case config.DriverX11:
		if !X11Available(cfg.Display) {
			return nil, fmt.Errorf("x11 driver requested for display %q, but xdotool or scrot/import is unavailable", cfg.Display)
		}
		return newX11(cfg), nil
	case config.DriverWayland:
		return newWayland(cfg)
	case config.DriverAuto, "":
		if runtime.GOOS == "windows" {
			return NewWindowsDriver(), nil
		}
		if MacAvailable() {
			return NewMacDriver(), nil
		}
		if runtime.GOOS == "linux" {
			kind, err := linuxDriver(os.Getenv, X11Available(cfg.Display))
			if err != nil {
				return nil, err
			}
			cfg.Driver = kind
			return NewDriver(cfg)
		}
		if X11Available(cfg.Display) {
			return newX11(cfg), nil
		}
		return NewMockDriver(), nil
	default:
		return nil, fmt.Errorf("unknown driver %q", cfg.Driver)
	}
}

func newX11(cfg config.Config) *X11Driver {
	x := NewX11Driver(cfg.Display)
	x.trust = cfg.TrustDesktop
	return x
}
