//go:build windows

package ui

import (
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows/registry"
)

// appPath is where an app says its executable is (App Paths).
func appPath(exe string) string {
	for _, root := range []registry.Key{registry.CURRENT_USER, registry.LOCAL_MACHINE} {
		if p := program(regString(root, `SOFTWARE\Microsoft\Windows\CurrentVersion\App Paths\`+exe, "")); p != "" {
			return p
		}
	}
	return ""
}

// browsers are the ones registered in Windows.
func browsers() []App {
	const base = `SOFTWARE\Clients\StartMenuInternet`
	var out []App
	seen := map[string]bool{}
	for _, root := range []registry.Key{registry.CURRENT_USER, registry.LOCAL_MACHINE} {
		k, err := registry.OpenKey(root, base, registry.ENUMERATE_SUB_KEYS)
		if err != nil {
			continue
		}
		names, _ := k.ReadSubKeyNames(-1)
		k.Close()
		for _, n := range names {
			exe := program(regString(root, base+`\`+n+`\shell\open\command`, ""))
			label := regString(root, base+`\`+n, "")
			id := "browser:" + strings.ToLower(strings.TrimSuffix(filepath.Base(exe), ".exe"))
			if exe == "" || label == "" || seen[id] || strings.EqualFold(filepath.Base(exe), "iexplore.exe") {
				continue
			}
			seen[id] = true
			out = append(out, App{ID: id, Label: label, Kind: "browser", Exe: exe})
		}
	}
	return out
}

func regString(root registry.Key, path, name string) string {
	k, err := registry.OpenKey(root, path, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer k.Close()
	v, _, err := k.GetStringValue(name)
	if err != nil {
		return ""
	}
	return v
}

// program takes the executable out of a registered command line, "" when it is
// not there any more.
func program(cmd string) string {
	cmd = strings.TrimSpace(cmd)
	if strings.HasPrefix(cmd, `"`) {
		cmd, _, _ = strings.Cut(cmd[1:], `"`)
	} else if i := strings.Index(strings.ToLower(cmd), ".exe"); i >= 0 {
		cmd = cmd[:i+4]
	}
	cmd = os.Expand(cmd, os.Getenv)
	if st, err := os.Stat(cmd); err != nil || st.IsDir() {
		return ""
	}
	return cmd
}

// chooseApp is Windows' own "Open with" list, with every app it knows.
func chooseApp(path string) []string {
	return []string{filepath.Join(os.Getenv("SystemRoot"), "System32", "OpenWith.exe"), path}
}
