//go:build windows

package webui_test

import "os/exec"

func setpgid(cmd *exec.Cmd) {}
func killGroup(cmd *exec.Cmd) {
	if cmd.Process != nil {
		cmd.Process.Kill()
	}
}
