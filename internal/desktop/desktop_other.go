//go:build !windows

package desktop

import (
	"errors"
	"os/exec"
)

func allDown([]int) bool         { return false }
func hideWindow(*exec.Cmd)       {}
func openDefault(t string) error { return exec.Command("xdg-open", t).Start() }

func parseHotkey(string) ([]int, error) {
	return nil, errors.New("desktop voice is only supported on Windows")
}
