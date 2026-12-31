package workspace

import (
	"os/exec"
	"strconv"
	"syscall"
)

// ownGroup hides the console window and makes a stop end the whole tree.
func ownGroup(cmd *exec.Cmd) {
	const createNoWindow = 0x08000000
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
	cmd.Cancel = func() error {
		kill := exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(cmd.Process.Pid))
		kill.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
		if kill.Run() == nil {
			return nil
		}
		return cmd.Process.Kill()
	}
}
