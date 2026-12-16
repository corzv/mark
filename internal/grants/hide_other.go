//go:build !windows

package grants

import "os/exec"

func hide(*exec.Cmd) {}
