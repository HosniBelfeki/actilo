package driver

import (
	"fmt"
	"runtime"

	"github.com/HosniBelfeki/actilo/pkg/config"
)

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
