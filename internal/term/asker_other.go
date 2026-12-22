//go:build !windows

package term

import "os/exec"

func consoleReads(int) (reading, known bool) { return false, false }

func apartFromConsole(*exec.Cmd) {}
