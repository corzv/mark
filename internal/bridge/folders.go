package bridge

import (
	"os"
	"path/filepath"
	"time"
)

// projectDir is the folder the owner's session works in.
func (b *Bridge) projectDir() string {
	dir, _ := b.cfg.ProjectDir(b.project)
	return dir
}

// folderRepos counts the git repositories directly inside each work folder, for
// the window; recounted at most once a minute.
func (b *Bridge) folderRepos(folders map[string]string) map[string]int {
	b.reposMu.Lock()
	defer b.reposMu.Unlock()
	if b.reposAt.After(time.Now().Add(-time.Minute)) && b.repos != nil {
		return b.repos
	}
	out := make(map[string]int, len(folders))
	for name, dir := range folders {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		n := 0
		for _, e := range entries {
			if e.IsDir() {
				if _, err := os.Stat(filepath.Join(dir, e.Name(), ".git")); err == nil {
					n++
				}
			}
		}
		out[name] = n
	}
	b.repos, b.reposAt = out, time.Now()
	return out
}
