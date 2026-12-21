//go:build windows

package term

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"sync"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

// conpty is a process running on a Windows pseudo console.
type conpty struct {
	hpc     windows.Handle
	in      *os.File // we write the keyboard here
	out     *os.File // the console's screen output comes from here
	proc    windows.Handle
	pid     uint32
	closeMu sync.Once
	exited  chan struct{}
	code    uint32
}

var (
	jobOnce sync.Once
	job     windows.Handle
)

// jobObject is a job Windows closes, killing what is in it, when Mark exits for
// any reason: no shell or claude survives Mark.
func jobObject() windows.Handle {
	jobOnce.Do(func() {
		h, err := windows.CreateJobObject(nil, nil)
		if err != nil {
			return
		}
		info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
		info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
		if _, err := windows.SetInformationJobObject(h, windows.JobObjectExtendedLimitInformation,
			uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
			windows.CloseHandle(h)
			return
		}
		job = h
	})
	return job
}

func startPTY(argv []string, dir string, env []string, cols, rows int) (pty, error) {
	if len(argv) == 0 {
		return nil, errors.New("no command")
	}
	var ptyIn, inW, outR, ptyOut windows.Handle
	if err := windows.CreatePipe(&ptyIn, &inW, nil, 0); err != nil {
		return nil, fmt.Errorf("pipe: %w", err)
	}
	if err := windows.CreatePipe(&outR, &ptyOut, nil, 0); err != nil {
		windows.CloseHandle(ptyIn)
		windows.CloseHandle(inW)
		return nil, fmt.Errorf("pipe: %w", err)
	}
	var hpc windows.Handle
	if err := windows.CreatePseudoConsole(coord(cols, rows), ptyIn, ptyOut, 0, &hpc); err != nil {
		for _, h := range []windows.Handle{ptyIn, inW, outR, ptyOut} {
			windows.CloseHandle(h)
		}
		return nil, fmt.Errorf("pseudo console: %w", err)
	}
	// The console holds its own copies of its ends.
	windows.CloseHandle(ptyIn)
	windows.CloseHandle(ptyOut)

	p := &conpty{hpc: hpc, in: os.NewFile(uintptr(inW), "pty-in"), out: os.NewFile(uintptr(outR), "pty-out"), exited: make(chan struct{})}
	fail := func(err error) (pty, error) {
		windows.ClosePseudoConsole(hpc)
		p.in.Close()
		p.out.Close()
		return nil, err
	}

	attrs, err := windows.NewProcThreadAttributeList(1)
	if err != nil {
		return fail(err)
	}
	defer attrs.Delete()
	// The attribute's value is the HPCON itself, not a pointer to it.
	if err := attrs.Update(windows.PROC_THREAD_ATTRIBUTE_PSEUDOCONSOLE, *(*unsafe.Pointer)(unsafe.Pointer(&hpc)), unsafe.Sizeof(hpc)); err != nil {
		return fail(err)
	}
	si := windows.StartupInfoEx{ProcThreadAttributeList: attrs.List()}
	si.Cb = uint32(unsafe.Sizeof(si))
	// Without this the child may inherit Mark's own std handles (a log file, a pipe)
	// instead of talking to the pseudo console.
	si.Flags = windows.STARTF_USESTDHANDLES

	cmdline, err := windows.UTF16PtrFromString(makeCmdLine(argv))
	if err != nil {
		return fail(err)
	}
	var dirp *uint16
	if dir != "" {
		if dirp, err = windows.UTF16PtrFromString(dir); err != nil {
			return fail(err)
		}
	}
	block := envBlock(env)
	var pi windows.ProcessInformation
	flags := uint32(windows.EXTENDED_STARTUPINFO_PRESENT | windows.CREATE_UNICODE_ENVIRONMENT)
	if err := windows.CreateProcess(nil, cmdline, nil, nil, false, flags, &block[0], dirp, &si.StartupInfo, &pi); err != nil {
		return fail(fmt.Errorf("start %s: %w", argv[0], err))
	}
	windows.CloseHandle(pi.Thread)
	if j := jobObject(); j != 0 {
		_ = windows.AssignProcessToJobObject(j, pi.Process)
	}
	p.proc, p.pid = pi.Process, pi.ProcessId
	go func() {
		_, _ = windows.WaitForSingleObject(p.proc, windows.INFINITE)
		_ = windows.GetExitCodeProcess(p.proc, &p.code)
		close(p.exited)
	}()
	return p, nil
}

func coord(cols, rows int) windows.Coord {
	return windows.Coord{X: int16(max(cols, 2)), Y: int16(max(rows, 1))}
}

func (p *conpty) Read(b []byte) (int, error)  { return p.out.Read(b) }
func (p *conpty) Write(b []byte) (int, error) { return p.in.Write(b) }
func (p *conpty) Resize(cols, rows int) error {
	return windows.ResizePseudoConsole(p.hpc, coord(cols, rows))
}
func (p *conpty) PID() int                { return int(p.pid) }
func (p *conpty) Exited() <-chan struct{} { return p.exited }
func (p *conpty) ExitCode() int           { <-p.exited; return int(p.code) }

// Close kills the process and its children and closes the console. The reader
// must keep draining output while it runs: ClosePseudoConsole waits for it.
func (p *conpty) Close() error {
	p.closeMu.Do(func() {
		select {
		case <-p.exited:
		default:
			killTree(int(p.pid))
		}
		p.in.Close()
		windows.ClosePseudoConsole(p.hpc)
		p.out.Close()
		windows.CloseHandle(p.proc)
	})
	return nil
}

// killTree kills the process and every child it spawned.
func killTree(pid int) {
	h, err := windows.OpenProcess(windows.PROCESS_TERMINATE, false, uint32(pid))
	if err == nil {
		defer windows.CloseHandle(h)
	}
	// taskkill walks the tree (node, MCP servers, builds…) that the shell started.
	cmd := hiddenCommand("taskkill", "/T", "/F", "/PID", strconv.Itoa(pid))
	if cmd.Run() != nil && h != 0 {
		_ = windows.TerminateProcess(h, 1)
	}
}

// envBlock is env as a Windows environment block: NUL-separated, NUL-terminated.
func envBlock(env []string) []uint16 {
	var b []uint16
	for _, kv := range env {
		b = append(b, utf16.Encode([]rune(kv))...)
		b = append(b, 0)
	}
	if len(b) == 0 {
		b = append(b, 0)
	}
	return append(b, 0)
}

// makeCmdLine quotes argv the way CommandLineToArgvW reads it back.
func makeCmdLine(argv []string) string {
	s := ""
	for i, a := range argv {
		if i > 0 {
			s += " "
		}
		s += windows.EscapeArg(a)
	}
	return s
}
