//go:build !windows

package claude

import (
	"os/exec"
	"syscall"
)

func setProcAttr(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

// killTree kills the whole process group started for Claude Code.
func killTree(pid int) {
	_ = syscall.Kill(-pid, syscall.SIGKILL)
}
