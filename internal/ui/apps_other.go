//go:build !windows

package ui

import "os/exec"

func appPath(exe string) string { p, _ := exec.LookPath(exe); return p }

func browsers() []App { return nil }

func chooseApp(path string) []string { return []string{"xdg-open", path} }
