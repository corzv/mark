//go:build !windows

package console

import "mark/internal/config"

// Up, Alive and Start are Windows' for now, as the window is.
func Up(*config.Config) (int, bool) { return 0, false }
func Alive(int) bool                { return false }
func Start(*config.Config)          {}
