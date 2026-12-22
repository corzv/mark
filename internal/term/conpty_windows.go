//go:build windows

package term

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// console is the pseudo console API: Mark's own copy, or the one in Windows.
type console struct {
	own                   bool
	create, resize, close uintptr // own only
}

var (
	ownOnce sync.Once
	ownCon  console
	ownErr  error
)

// loadConsole puts Mark's console under dir and loads it, once. Without it (no
// room, an antivirus, MARK_SYSTEM_CONPTY=1) the console in Windows is used.
func loadConsole(dir string) (console, error) {
	if ConsoleDir != "" {
		dir = ConsoleDir
	}
	ownOnce.Do(func() { ownCon, ownErr = loadOwnConsole(dir) })
	return ownCon, ownErr
}

func loadOwnConsole(dir string) (console, error) {
	if len(conptyDLL) == 0 || dir == "" || os.Getenv("MARK_SYSTEM_CONPTY") != "" {
		return console{}, nil
	}
	dir, err := filepath.Abs(filepath.Join(dir, "run", "conpty", conptyVersion))
	if err != nil {
		return console{}, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return console{}, err
	}
	// conpty.dll starts the OpenConsole.exe next to it.
	for name, data := range map[string][]byte{"OpenConsole.exe": openConsoleEXE, "conpty.dll": conptyDLL} {
		if err := writeOnce(filepath.Join(dir, name), data); err != nil {
			return console{}, err
		}
	}
	h, err := windows.LoadLibraryEx(filepath.Join(dir, "conpty.dll"), 0, windows.LOAD_WITH_ALTERED_SEARCH_PATH)
	if err != nil {
		return console{}, fmt.Errorf("load conpty.dll: %w", err)
	}
	c := console{own: true}
	for name, p := range map[string]*uintptr{"ConptyCreatePseudoConsole": &c.create, "ConptyResizePseudoConsole": &c.resize, "ConptyClosePseudoConsole": &c.close} {
		if *p, err = windows.GetProcAddress(h, name); err != nil {
			return console{}, fmt.Errorf("conpty.dll: %s: %w", name, err)
		}
	}
	return c, nil
}

// writeOnce leaves data at path; a file that already holds it is left alone (it
// may be running).
func writeOnce(path string, data []byte) error {
	if b, err := os.ReadFile(path); err == nil && bytes.Equal(b, data) {
		return nil
	}
	tmp := fmt.Sprintf("%s.%d.tmp", path, os.Getpid())
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// packCoord is a COORD as it is passed by value.
func packCoord(c windows.Coord) uintptr {
	return uintptr(uint32(uint16(c.X)) | uint32(uint16(c.Y))<<16)
}

func hresult(r uintptr) error {
	if int32(r) >= 0 {
		return nil
	}
	return fmt.Errorf("HRESULT %#x", uint32(r))
}

func (c console) open(size windows.Coord, in, out windows.Handle) (windows.Handle, error) {
	var h windows.Handle
	if !c.own {
		return h, windows.CreatePseudoConsole(size, in, out, 0, &h)
	}
	r, _, _ := syscall.SyscallN(c.create, packCoord(size), uintptr(in), uintptr(out), 0, uintptr(unsafe.Pointer(&h)))
	if err := hresult(r); err != nil {
		return 0, err
	}
	if h == 0 {
		return 0, errors.New("no pseudo console")
	}
	return h, nil
}

func (c console) setSize(h windows.Handle, size windows.Coord) error {
	if !c.own {
		return windows.ResizePseudoConsole(h, size)
	}
	r, _, _ := syscall.SyscallN(c.resize, uintptr(h), packCoord(size))
	return hresult(r)
}

func (c console) shut(h windows.Handle) {
	if !c.own {
		windows.ClosePseudoConsole(h)
		return
	}
	_, _, _ = syscall.SyscallN(c.close, uintptr(h))
}
