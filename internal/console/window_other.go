//go:build !windows

package console

import (
	"errors"

	"mark/internal/config"
)

// RunWindow needs WebView2, which only exists on Windows.
func RunWindow(*config.Config) error { return errors.New("the window needs Windows") }
