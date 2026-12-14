//go:build !windows

package voice

import "os/exec"

func killWithParent(*exec.Cmd) {}
