package driver

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"

	"github.com/HosniBelfeki/actilo/pkg/config"
)

// linuxDesktop refuses a real Linux desktop that Actilo cannot use, and says
// why. The demo desktop would look as if Actilo worked. Without any desktop, as
// on a server, there is nothing to refuse.
func linuxDesktop(env func(string) string, x11Tools bool) error {
	if env("WAYLAND_DISPLAY") != "" || strings.EqualFold(env("XDG_SESSION_TYPE"), "wayland") {
		return errors.New("this is a Wayland session, and Actilo cannot control Wayland desktops yet. Log in to an X11 (Xorg) session if your system has one, or use --driver mock for the demo")
	}
	if (env("DISPLAY") != "" || env("ACTILO_DISPLAY") != "") && !x11Tools {
		return errors.New("Actilo needs xdotool and scrot on this desktop. Install them, for example with: sudo apt install xdotool scrot xclip")
	}
	return nil
}

// NewDriver instantiates the requested desktop driver or auto-detects
// Windows, macOS or X11, and falls back to the mock desktop.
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
	case config.DriverAuto, "":
		if runtime.GOOS == "windows" {
			return NewWindowsDriver(), nil
		}
		if MacAvailable() {
			return NewMacDriver(), nil
		}
		if runtime.GOOS == "linux" {
			if err := linuxDesktop(os.Getenv, X11Available(cfg.Display)); err != nil {
				return nil, err
			}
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
