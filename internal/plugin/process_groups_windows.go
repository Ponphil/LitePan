//go:build windows

package plugin

import "os/exec"

func configurePluginProcess(*exec.Cmd) {}

func killPluginProcess(cmd *exec.Cmd) error {
	if cmd == nil || cmd.Process == nil {
		return nil
	}
	return cmd.Process.Kill()
}
