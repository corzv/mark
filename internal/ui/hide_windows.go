//go:build windows

package ui

import (
	"os/exec"
	"syscall"
)

// hideWindow keeps a helper process (git) from flashing a console window.
func hideWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x08000000, HideWindow: true}
}
