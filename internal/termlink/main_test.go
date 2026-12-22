package termlink

import (
	"os"
	"path/filepath"
	"testing"

	"mark/internal/term"
)

func TestMain(m *testing.M) {
	if c, err := os.UserCacheDir(); err == nil {
		term.ConsoleDir = filepath.Join(c, "mark-test") // outlives each test's folder
	}
	os.Exit(m.Run())
}
