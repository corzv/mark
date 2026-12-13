//go:build windows

package desktop

import (
	"fmt"
	"os/exec"
	"strings"
	"syscall"
)

var getAsyncKeyState = syscall.NewLazyDLL("user32.dll").NewProc("GetAsyncKeyState")

func allDown(keys []int) bool {
	for _, k := range keys {
		r, _, _ := getAsyncKeyState.Call(uintptr(k))
		if r&0x8000 == 0 {
			return false
		}
	}
	return len(keys) > 0
}

func hideWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x08000000, HideWindow: true}
}

func openDefault(target string) error {
	cmd := exec.Command("rundll32", "url.dll,FileProtocolHandler", target)
	return cmd.Start()
}

var namedKeys = map[string]int{
	"ctrl": 0x11, "control": 0x11, "alt": 0x12, "shift": 0x10, "win": 0x5B,
	"space": 0x20, "capslock": 0x14, "scrolllock": 0x91, "pause": 0x13,
}

// parseHotkey turns "ctrl+alt+m" into virtual-key codes.
func parseHotkey(s string) ([]int, error) {
	if s == "" {
		s = "ctrl+alt+m"
	}
	var keys []int
	for _, part := range strings.Split(strings.ToLower(s), "+") {
		part = strings.TrimSpace(part)
		switch {
		case namedKeys[part] != 0:
			keys = append(keys, namedKeys[part])
		case len(part) == 1 && part[0] >= 'a' && part[0] <= 'z':
			keys = append(keys, int(part[0]-'a')+0x41)
		case len(part) == 1 && part[0] >= '0' && part[0] <= '9':
			keys = append(keys, int(part[0]-'0')+0x30)
		case len(part) >= 2 && part[0] == 'f':
			var n int
			if _, err := fmt.Sscanf(part[1:], "%d", &n); err == nil && n >= 1 && n <= 24 {
				keys = append(keys, 0x70+n-1)
				continue
			}
			return nil, fmt.Errorf("unknown key %q in hotkey %q", part, s)
		default:
			return nil, fmt.Errorf("unknown key %q in hotkey %q", part, s)
		}
	}
	return keys, nil
}
