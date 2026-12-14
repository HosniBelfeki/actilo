//go:build !windows

package driver

// NewWindowsDriver is unavailable on non-Windows hosts.
func NewWindowsDriver() DesktopDriver {
	return nil
}
