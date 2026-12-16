//go:build windows

package main

import (
	"errors"
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	kernel32               = windows.NewLazySystemDLL("kernel32.dll")
	procGetConsoleProcList = kernel32.NewProc("GetConsoleProcessList")
	procGetConsoleWindow   = kernel32.NewProc("GetConsoleWindow")
	procShowWindow         = windows.NewLazySystemDLL("user32.dll").NewProc("ShowWindow")
)

// singleInstance holds a named mutex for the life of the process, so a second
// assistant can't start: two would share one WhatsApp device and keep kicking
// each other off the connection.
func singleInstance() error {
	name, _ := windows.UTF16PtrFromString(`Local\MarkAssistant`)
	h, err := windows.CreateMutex(nil, false, name)
	if errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		if h != 0 {
			_ = windows.CloseHandle(h)
		}
		return errors.New("Mark is already running; open its window with `mark console`")
	}
	return err // the handle stays open until the process exits
}

// launchedByDoubleClick reports whether mark.exe got a console of its own
// (Explorer, a shortcut) instead of running in a terminal or under the supervisor,
// which sends its output to a log file.
func launchedByDoubleClick() bool {
	var mode uint32
	if windows.GetConsoleMode(windows.Handle(os.Stdout.Fd()), &mode) != nil {
		return false // output goes to a file or a pipe
	}
	var pids [2]uint32
	n, _, _ := procGetConsoleProcList.Call(uintptr(unsafe.Pointer(&pids[0])), 2)
	return n == 1
}

// showConsole hides or shows the console window mark.exe was given.
func showConsole(show bool) {
	h, _, _ := procGetConsoleWindow.Call()
	if h == 0 {
		return
	}
	cmd := uintptr(0) // SW_HIDE
	if show {
		cmd = 5 // SW_SHOW
	}
	procShowWindow.Call(h, cmd)
}
