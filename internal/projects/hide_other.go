//go:build !windows

package projects

import "os/exec"

func hide(*exec.Cmd) {}
