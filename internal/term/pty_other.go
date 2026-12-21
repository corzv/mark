//go:build !windows

package term

import "errors"

func startPTY(argv []string, dir string, env []string, cols, rows int) (pty, error) {
	return nil, errors.New("Mark's terminals need Windows (ConPTY)")
}
