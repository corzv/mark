//go:build windows

package console

import (
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"golang.org/x/sys/windows"

	"mark/internal/config"
	"mark/internal/term"
	"mark/internal/ui"
)

// Mark lives with its window unless desktop.keep_running is set: opening the
// window starts Mark (through its scheduled task, so the supervisor still restarts
// it after a crash), and closing it stops Mark and every process it runs.

const createNoWindow = 0x08000000

func hidden(cmd *exec.Cmd) *exec.Cmd {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: createNoWindow, HideWindow: true}
	return cmd
}

// markUp reports whether Mark's window server answers.
func markUp(cfg *config.Config) (ui.Info, bool) {
	info, err := ui.ReadInfo(cfg.DataDir)
	return info, err == nil && processAlive(info.PID) && reachable(info.URL)
}

// Up is the PID of the Mark that answers.
func Up(cfg *config.Config) (int, bool) {
	info, ok := markUp(cfg)
	return info.PID, ok
}

// Alive reports whether a process runs.
func Alive(pid int) bool { return processAlive(pid) }

// Start starts Mark: its supervisor does if it is waiting to, or its task.
func Start(cfg *config.Config) {
	_ = os.WriteFile(RestartFlag(), nil, 0o600)
	startMark(cfg)
}

// startMark starts Mark if it is not running. The scheduled task runs the
// supervisor (it ignores the request while one already runs); without the task,
// as in a development build, it starts this executable directly.
func startMark(cfg *config.Config) {
	if _, ok := markUp(cfg); ok {
		return
	}
	if err := hidden(exec.Command("schtasks", "/Run", "/TN", "Mark")).Run(); err == nil {
		return
	}
	exe, err := os.Executable()
	if err != nil {
		return
	}
	exe = filepath.Join(filepath.Dir(exe), "mark.exe") // the window may run from markw.exe
	if _, err := os.Stat(exe); err != nil {
		home, _ := config.HomeDir() // the watcher of an update runs from a copy
		exe = filepath.Join(home, "bin", "mark.exe")
	}
	args := []string{}
	if p := cfg.Path(); p != "" {
		args = append(args, "-config", p)
	}
	log, err := os.OpenFile(filepath.Join(cfg.DataDir, "mark.log"), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return
	}
	defer log.Close()
	cmd := hidden(exec.Command(exe, args...))
	cmd.Dir = cfg.DataDir
	cmd.Stdout, cmd.Stderr = log, log
	cmd.SysProcAttr.CreationFlags |= windows.CREATE_NEW_PROCESS_GROUP
	_ = cmd.Start()
}

// stopMark stops Mark and everything it started: it asks Mark to shut down (Mark
// closes Claude, the team's sessions and its MCP servers on the way out), waits,
// and kills the process tree if it is still there.
func stopMark(cfg *config.Config) {
	_ = os.WriteFile(StopFlag(), nil, 0o600) // the supervisor must not bring it back
	defer term.StopHost(cfg.DataDir)         // Mark ends its terminals; this is for when it was not there
	info, err := ui.ReadInfo(cfg.DataDir)
	if err != nil || !processAlive(info.PID) {
		return
	}
	req, _ := http.NewRequest("POST", info.URL+"/api/shutdown", nil)
	req.Header.Set("X-Mark", "1")
	req.Header.Set("Authorization", "Bearer "+info.Token)
	c := http.Client{Timeout: 3 * time.Second}
	if resp, err := c.Do(req); err == nil {
		resp.Body.Close()
	}
	for deadline := time.Now().Add(12 * time.Second); time.Now().Before(deadline); time.Sleep(200 * time.Millisecond) {
		if !processAlive(info.PID) {
			return
		}
	}
	_ = hidden(exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(info.PID))).Run()
}
