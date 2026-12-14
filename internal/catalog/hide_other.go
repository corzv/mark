//go:build !windows

package catalog

import "os/exec"

func hide(*exec.Cmd) {}
