//go:build windows

package process

import (
	"os/exec"
	"strconv"
)

func configureProcAttr(_ *exec.Cmd) {}

func SignalProcessTree(pid int, force bool) bool {
	if pid <= 0 {
		return true
	}
	args := []string{"/pid", strconv.Itoa(pid), "/t"}
	if force {
		args = append(args, "/f")
	}
	cmd := exec.Command("taskkill", args...)
	out, err := cmd.Output()
	if err != nil {
		return len(out) > 0
	}
	return true
}

func isProcessAlive(pid int) bool {
	return pid > 0
}
