//go:build windows

package ui

import "golang.org/x/sys/windows"

// openLocal opens a file in its default app the way Explorer's double click
// does (ShellExecute "open"): no "is this file from a trusted source?" prompt,
// which a URL handler raises for local files.
func openLocal(path string) error {
	verb, _ := windows.UTF16PtrFromString("open")
	file, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	return windows.ShellExecute(0, verb, file, nil, nil, windows.SW_SHOWNORMAL)
}
