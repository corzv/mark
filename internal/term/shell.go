package term

import (
	_ "embed"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

//go:embed integration.ps1
var integrationPS1 []byte

// Shells lists the shells this PC has, for the window's "new tab" menu.
func Shells() []string {
	var out []string
	for _, n := range []string{"pwsh", "powershell", "cmd", "bash", "wsl"} {
		if _, err := shellPath(n); err == nil {
			out = append(out, n)
		}
	}
	return out
}

func shellPath(name string) (string, error) {
	switch name {
	case "pwsh":
		return exec.LookPath("pwsh.exe")
	case "powershell":
		return exec.LookPath("powershell.exe")
	case "cmd":
		if c := os.Getenv("ComSpec"); c != "" {
			return c, nil
		}
		return exec.LookPath("cmd.exe")
	case "bash":
		for _, p := range []string{
			filepath.Join(os.Getenv("ProgramFiles"), "Git", "bin", "bash.exe"),
			filepath.Join(os.Getenv("LOCALAPPDATA"), "Programs", "Git", "bin", "bash.exe"),
		} {
			if _, err := os.Stat(p); err == nil {
				return p, nil
			}
		}
		return "", fmt.Errorf("Git Bash not found")
	case "wsl":
		return exec.LookPath("wsl.exe")
	}
	if _, err := os.Stat(name); err == nil {
		return name, nil
	}
	return exec.LookPath(name)
}

// shellCommand returns the name and command line for a shell, with Mark's
// integration loaded where it has one.
func (m *Manager) shellCommand(name string) (string, []string, error) {
	if name == "" {
		name = m.Shell
	}
	if name == "" {
		name = "pwsh"
		if _, err := shellPath(name); err != nil {
			name = "powershell"
		}
	}
	exe, err := shellPath(name)
	if err != nil {
		return "", nil, err
	}
	base := strings.TrimSuffix(strings.ToLower(filepath.Base(exe)), ".exe")
	switch base {
	case "pwsh", "powershell":
		script, err := m.integrationScript()
		if err != nil {
			m.Log.Warn("shell integration unavailable", "err", err)
			return base, []string{exe, "-NoLogo"}, nil
		}
		return base, []string{exe, "-NoLogo", "-NoExit", "-Command", ". '" + strings.ReplaceAll(script, "'", "''") + "'"}, nil
	case "cmd":
		// cmd's PROMPT understands $E (escape) and $_ (new line): report the folder
		// (OSC 9;9) and the prompt (OSC 133); with blocks, the folder goes dim on its own line.
		if m.Blocks {
			return base, []string{exe, "/K", `prompt $E]133;D$E\$E]9;9;$P$E\$_$E]133;A$E\$E[90m$P$E[0m$_$E]133;B$E\`}, nil
		}
		return base, []string{exe, "/K", `prompt $E]133;D$E\$E]9;9;$P$E\$E]133;A$E\$P$G$E]133;B$E\`}, nil
	case "bash":
		return base, []string{exe, "--login", "-i"}, nil
	}
	return base, []string{exe}, nil
}

// integrationScript writes the PowerShell integration where pwsh can load it.
func (m *Manager) integrationScript() (string, error) {
	dir := filepath.Join(m.DataDir, "run", "shell")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	p := filepath.Join(dir, "mark-integration.ps1")
	if b, err := os.ReadFile(p); err == nil && string(b) == string(integrationPS1) {
		return p, nil
	}
	return p, os.WriteFile(p, integrationPS1, 0o600)
}
