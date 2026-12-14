package catalog

import (
	"os/exec"
	"syscall"
)

// hide keeps stdio servers from opening a console window.
func hide(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x08000000, HideWindow: true}
}
