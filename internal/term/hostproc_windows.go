//go:build windows

package term

import (
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"
)

// StartHost runs cmd as the terminals' host: apart from this process, its
// console and, when Windows allows it, its job, so it stays when Mark goes.
func StartHost(cmd *exec.Cmd) error {
	const flags = windows.CREATE_NO_WINDOW | windows.CREATE_NEW_PROCESS_GROUP
	args := cmd.Args
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: flags | windows.CREATE_BREAKAWAY_FROM_JOB}
	err := cmd.Start()
	if err != nil { // a job that lets nobody out
		again := exec.Command(cmd.Path, args[1:]...)
		again.Dir, again.Env = cmd.Dir, cmd.Env
		again.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: flags}
		if err = again.Start(); err != nil {
			return err
		}
		cmd = again
	}
	return cmd.Process.Release()
}
