// Command markw opens Mark's window. It is built as a Windows GUI program
// (-ldflags -H=windowsgui), so opening it never shows a terminal, and closing a
// terminal can't take the window, and Mark with it, down.
//
//	markw [-config path]
package main

// The icon in rsrc_windows_amd64.syso comes from assets/mark.ico; regenerate it with go generate.
//go:generate go run github.com/tc-hib/go-winres@v0.3.3 simply --arch amd64 --manifest none --icon ../../assets/mark.ico --product-name Mark --file-description Mark

import (
	"flag"
	"os"
	"os/exec"
	"path/filepath"

	"mark/internal/config"
	"mark/internal/console"
)

func main() {
	configPath := flag.String("config", "", "path to config.yaml (default ~/.mark/config.yaml)")
	flag.Parse()
	cfg, err := load(*configPath)
	if err == nil {
		err = console.RunWindow(cfg)
	}
	if err != nil {
		terminalView(*configPath)
		os.Exit(1)
	}
}

func load(path string) (*config.Config, error) {
	if path == "" {
		p, err := config.DefaultPath()
		if err != nil {
			return nil, err
		}
		path = p
	}
	cfg, err := config.Load(path)
	if err != nil {
		return nil, err
	}
	return cfg, os.MkdirAll(cfg.DataDir, 0o700)
}

// terminalView falls back to mark.exe's terminal view, which also shows the error.
func terminalView(configPath string) {
	exe, err := os.Executable()
	if err != nil {
		return
	}
	args := []string{"console", "-terminal"}
	if configPath != "" {
		args = append(args, "-config", configPath)
	}
	_ = exec.Command(filepath.Join(filepath.Dir(exe), "mark.exe"), args...).Start()
}
