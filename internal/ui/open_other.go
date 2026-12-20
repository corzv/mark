//go:build !windows

package ui

import "os/exec"

func openLocal(path string) error { return exec.Command("xdg-open", path).Start() }
