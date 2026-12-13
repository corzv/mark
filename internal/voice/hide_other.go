//go:build !windows

package voice

import "os/exec"

func hide(*exec.Cmd) {}
