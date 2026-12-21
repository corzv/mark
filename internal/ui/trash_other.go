//go:build !windows

package ui

import (
	"os/exec"
	"path/filepath"
)

// toTrash moves path to the desktop's trash.
func toTrash(path string) error { return exec.Command("gio", "trash", path).Run() }

// reveal opens the folder holding path.
func reveal(path string) error { return exec.Command("xdg-open", filepath.Dir(path)).Start() }
