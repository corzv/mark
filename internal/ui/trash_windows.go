//go:build windows

package ui

import (
	"errors"
	"os/exec"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var procSHFileOperation = windows.NewLazySystemDLL("shell32.dll").NewProc("SHFileOperationW")

// shFileOp is SHFILEOPSTRUCTW.
type shFileOp struct {
	hwnd    uintptr
	op      uint32
	from    *uint16
	to      *uint16
	flags   uint16
	aborted int32
	maps    uintptr
	title   *uint16
}

const (
	foDelete     = 3
	fofSilent    = 0x0004
	fofNoConfirm = 0x0010
	fofAllowUndo = 0x0040
	fofNoErrorUI = 0x0400
)

// toTrash moves path to the Recycle Bin, as Explorer's Delete does.
func toTrash(path string) error {
	u, err := syscall.UTF16FromString(path)
	if err != nil {
		return err
	}
	u = append(u, 0) // the list ends with two NULs
	op := shFileOp{op: foDelete, from: &u[0], flags: fofAllowUndo | fofNoConfirm | fofSilent | fofNoErrorUI}
	r, _, _ := procSHFileOperation.Call(uintptr(unsafe.Pointer(&op)))
	if r != 0 {
		return errors.New("could not move it to the Recycle Bin (is it open in another program?)")
	}
	if op.aborted != 0 {
		return errors.New("cancelled")
	}
	return nil
}

// reveal opens Explorer with path selected.
func reveal(path string) error {
	cmd := exec.Command("explorer.exe")
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: `explorer.exe /select,"` + path + `"`}
	return cmd.Start()
}
