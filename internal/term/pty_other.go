//go:build !windows

package term

import (
	"errors"
	"log/slog"
)

func startPTY(argv []string, dir string, env []string, cols, rows int, dataDir string, log *slog.Logger) (pty, error) {
	return nil, errors.New("Mark's terminals need Windows (ConPTY)")
}
