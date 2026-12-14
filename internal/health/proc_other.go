//go:build !windows

package health

import "os/exec"

func hide(*exec.Cmd) {}

// MemoryMB is not measured outside Windows.
func MemoryMB(int) float64 { return 0 }
