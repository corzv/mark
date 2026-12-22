//go:build !windows

package term

import "os/exec"

// StartHost runs cmd as the terminals' host, apart from this process.
func StartHost(cmd *exec.Cmd) error {
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}
