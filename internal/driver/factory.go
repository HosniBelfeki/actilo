package driver

import (
	"fmt"
	"runtime"

	"github.com/HosniBelfeki/actilo/pkg/config"
)

// NewDriver instantiates the requested desktop driver or auto-detects Windows/X11 vs Mock.
func NewDriver(cfg config.Config) (DesktopDriver, error) {
	switch cfg.Driver {
	case config.DriverMock:
		return NewMockDriver(), nil
	case config.DriverWindows:
		if runtime.GOOS != "windows" {
			return nil, fmt.Errorf("windows driver requested on %s", runtime.GOOS)
		}
		return NewWindowsDriver(), nil
	case config.DriverX11:
		if !X11Available(cfg.Display) {
			return nil, fmt.Errorf("x11 driver requested for display %q, but xdotool or scrot/import is unavailable", cfg.Display)
		}
		return NewX11Driver(cfg.Display), nil
	case config.DriverAuto, "":
		if runtime.GOOS == "windows" {
			return NewWindowsDriver(), nil
		}
		if X11Available(cfg.Display) {
			return NewX11Driver(cfg.Display), nil
		}
		return NewMockDriver(), nil
	default:
		return nil, fmt.Errorf("unknown driver %q", cfg.Driver)
	}
}
