//go:build !windows

package phonon

import "os/exec"

func hideWindow(*exec.Cmd) {}
