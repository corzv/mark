//go:build !windows

package console

import (
	"fmt"
	"syscall"
)

func enableANSI()       {}
func setTitle(t string) { fmt.Printf("\x1b]0;%s\x07", t) }

func processAlive(pid int) bool {
	return pid > 0 && syscall.Kill(pid, 0) == nil
}
