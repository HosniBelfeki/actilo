//go:build !linux

package driver

import (
	"fmt"
	"runtime"

	"github.com/HosniBelfeki/actilo/pkg/config"
)

func newWayland(config.Config) (DesktopDriver, error) {
	return nil, fmt.Errorf("wayland driver requested on %s", runtime.GOOS)
}
