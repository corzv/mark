//go:build windows

package term

import (
	"os/exec"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	kernel32          = windows.NewLazySystemDLL("kernel32.dll")
	procAttachConsole = kernel32.NewProc("AttachConsole")
	procFreeConsole   = kernel32.NewProc("FreeConsole")
	procInputEvents   = kernel32.NewProc("GetNumberOfConsoleInputEvents")
	procWriteInput    = kernel32.NewProc("WriteConsoleInputW")
	procReadInput     = kernel32.NewProc("ReadConsoleInputW")
	procPeekInput     = kernel32.NewProc("PeekConsoleInputW")
	procCtrlHandler   = kernel32.NewProc("SetConsoleCtrlHandler")
)

// inputRecord is INPUT_RECORD, as far as a menu event uses it.
type inputRecord struct {
	typ  uint16
	_    uint16
	data [4]uint32
}

const (
	menuEvent = 0x8 // the console's own; programs are told to ignore it
	menuMark  = 0x4D61
)

var ignoreCtrl = windows.NewCallback(func(uint32) uintptr { return 1 })

// consoleReads says whether something is reading the keyboard in pid's console.
// Keys that sit there unread say no. With none, it leaves an event that means
// nothing: a program that waits takes it at once; if it stays, nobody does, and
// it is taken back.
func consoleReads(pid int) (reading, known bool) {
	if r, _, _ := procAttachConsole.Call(uintptr(pid)); r == 0 {
		return false, false
	}
	defer procFreeConsole.Call()
	procCtrlHandler.Call(ignoreCtrl, 1)
	defer procCtrlHandler.Call(ignoreCtrl, 0)
	name, _ := windows.UTF16PtrFromString("CONIN$")
	h, err := windows.CreateFile(name, windows.GENERIC_READ|windows.GENERIC_WRITE, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		return false, false
	}
	defer windows.CloseHandle(h)
	// Git Bash and its programs take keys apart by themselves, Ctrl+C too, and
	// an event put among them can cost one: they are left alone.
	var mode uint32
	if windows.GetConsoleMode(h, &mode) != nil || mode&windows.ENABLE_PROCESSED_INPUT == 0 && mode&windows.ENABLE_INSERT_MODE != 0 {
		return false, false
	}
	left := func() uint32 {
		var n uint32
		if r, _, _ := procInputEvents.Call(uintptr(h), uintptr(unsafe.Pointer(&n))); r == 0 {
			return 1
		}
		return n
	}
	if left() > 0 {
		return false, true
	}
	ev, n := inputRecord{typ: menuEvent, data: [4]uint32{menuMark}}, uint32(0)
	if r, _, _ := procWriteInput.Call(uintptr(h), uintptr(unsafe.Pointer(&ev)), 1, uintptr(unsafe.Pointer(&n))); r == 0 {
		return false, false
	}
	for range 5 {
		time.Sleep(time.Millisecond)
		if left() == 0 {
			return true, true
		}
	}
	var got inputRecord
	if r, _, _ := procPeekInput.Call(uintptr(h), uintptr(unsafe.Pointer(&got)), 1, uintptr(unsafe.Pointer(&n))); r != 0 && n == 1 && got.typ == menuEvent && got.data[0] == menuMark {
		procReadInput.Call(uintptr(h), uintptr(unsafe.Pointer(&got)), 1, uintptr(unsafe.Pointer(&n)))
	}
	return false, true
}

// apartFromConsole starts the asker with no console of its own.
func apartFromConsole(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.DETACHED_PROCESS}
}
