//go:build !windows

package webui_test

import (
	"os/exec"
	"syscall"
)

// Chrome starts helper processes; killing the whole group stops them all before the profile
// directory is removed.
func setpgid(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} }
func killGroup(cmd *exec.Cmd) {
	if cmd.Process != nil {
		syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
}
