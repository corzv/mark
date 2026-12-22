package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"mark/internal/claude"
	"mark/internal/config"
	"mark/internal/console"
	"mark/internal/policy"
	"mark/internal/selfupdate"
	"mark/internal/term"
	"mark/internal/totp"
	"mark/internal/ui"
)

// itself is the installed Mark, for the commands and tools that change it.
func itself(cfg *config.Config) (*selfupdate.Mark, error) {
	home, err := config.HomeDir()
	if err != nil {
		return nil, err
	}
	return selfupdate.New(home, cfg.DataDir, cfg.Path()), nil
}

// apart starts this Mark's copy with args as a process that outlives it.
func apart(cfg *config.Config, args ...string) error {
	exe, err := selfupdate.Copy(cfg.DataDir)
	if err != nil {
		return err
	}
	if p := cfg.Path(); p != "" {
		args = append(args, "-config", p)
	}
	cmd := exec.Command(exe, args...)
	cmd.Dir = cfg.DataDir
	return term.StartHost(cmd)
}

// hostTerminals starts the process that keeps the terminals' consoles.
func hostTerminals(cfg *config.Config) term.Host {
	return func(string) error { return apart(cfg, "terminals") }
}

// fileLog is the log of a process that runs apart.
func fileLog(cfg *config.Config, name string) *slog.Logger {
	f, err := os.OpenFile(filepath.Join(cfg.DataDir, name), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return slog.New(slog.DiscardHandler)
	}
	return slog.New(slog.NewTextHandler(f, nil))
}

// runTerminals is `mark terminals`, the terminals' host.
func runTerminals(configPath string) error {
	cfg, err := loadConfig(configPath)
	if err != nil {
		return err
	}
	return term.Serve(context.Background(), cfg.DataDir, fileLog(cfg, "terminals.log"))
}

// selfHost is what the running Mark does to itself.
type selfHost struct {
	*selfupdate.Mark
	cfg  *config.Config
	stop func() // ends this Mark, leaving its terminals
}

func (s *selfHost) ConfigPath() string { return s.Config }

func (s *selfHost) Restart(what string, replaced []string, r *selfupdate.Resume) error {
	if err := s.Begin(what, os.Getpid(), replaced, r); err != nil {
		return err
	}
	if err := apart(s.cfg, "watch"); err != nil {
		return fmt.Errorf("start the watcher: %w", err)
	}
	_ = os.WriteFile(console.RestartFlag(), nil, 0o600)
	s.stop()
	return nil
}

// runWatch is `mark watch`: it sees a restart through (package selfupdate).
func runWatch(configPath string) error {
	cfg, err := loadConfig(configPath)
	if err != nil {
		return err
	}
	m, err := itself(cfg)
	if err != nil {
		return err
	}
	log := fileLog(cfg, "update.log")
	st := m.Watch(life(cfg))
	log.Info("change to Mark", "what", st.What, "phase", st.Phase, "err", st.Error)
	return nil
}

func life(cfg *config.Config) selfupdate.Life {
	return selfupdate.Life{
		Alive:   console.Alive,
		Healthy: func() (int, bool) { return console.Up(cfg) },
		Start:   func() { console.Start(cfg) },
		Kill: func(pid int) {
			if p, err := os.FindProcess(pid); err == nil {
				_ = p.Kill() // only it: its terminals are not its own
			}
		},
		Patience: 2 * time.Minute, Settle: 6 * time.Second,
	}
}

// runCheck is `mark check`: whether this Mark could start with this config.
func runCheck(configPath string) error {
	cfg, err := loadConfig(configPath)
	if err != nil {
		return err
	}
	if _, err := policy.New(cfg.Permissions.Rules, cfg.Permissions.Default); err != nil {
		return err
	}
	if _, err := claude.NewRunner(cfg.Claude.Path, slog.New(slog.DiscardHandler)); err != nil {
		return err
	}
	if _, err := totp.Load(totpKeyPath(cfg)); err != nil {
		return err
	}
	if _, err := newGuard(cfg, filepath.Join(cfg.DataDir, "inbox")); err != nil {
		return err
	}
	if p := cfg.Claude.StylePromptFile; p != "" {
		if _, err := os.Stat(p); err != nil {
			return err
		}
	}
	fmt.Println("ok")
	return nil
}

// runSelf is `mark restart` and `mark update`, from any terminal, Mark's too.
func runSelf(configPath, what string) error {
	cfg, err := loadConfig(configPath)
	if err != nil {
		return err
	}
	m, err := itself(cfg)
	if err != nil {
		return err
	}
	var replaced []string
	if what == "update" {
		if err := m.Build(context.Background(), true, func(s string) { fmt.Println(s) }); err != nil {
			return err
		}
		if replaced, err = m.Swap(); err != nil {
			return err
		}
	}
	pid, up := console.Up(cfg)
	if !up {
		if err := m.Begin(what, 0, replaced, nil); err != nil {
			return err
		}
		if err := apart(cfg, "watch"); err != nil {
			return err
		}
	} else if err := askRestart(cfg, what); err != nil {
		return err
	} else {
		fmt.Println("Mark restarts when what it is doing ends; your terminals go on.")
	}
	began := time.Now()
	for time.Since(began) < 15*time.Minute {
		time.Sleep(300 * time.Millisecond)
		st, ok := m.ReadState()
		if !ok || st.Phase == selfupdate.Restarting || st.At.Before(began) || pid != 0 && st.OldPID != pid && st.Phase == selfupdate.Done {
			continue
		}
		if st.Phase != selfupdate.Done {
			return fmt.Errorf("%s: %s", st.Phase, st.Error)
		}
		fmt.Println("Mark is back.")
		return nil
	}
	return errors.New("Mark did not come back in time; see update.log and mark.log in its folder")
}

func askRestart(cfg *config.Config, what string) error {
	info, err := ui.ReadInfo(cfg.DataDir)
	if err != nil {
		return err
	}
	body, _ := json.Marshal(map[string]any{"what": what})
	req, err := http.NewRequest(http.MethodPost, info.URL+"/api/restart", strings.NewReader(string(body)))
	if err != nil {
		return err
	}
	req.Header.Set("X-Mark", "1")
	req.Header.Set("Authorization", "Bearer "+info.Token)
	resp, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<10))
		return fmt.Errorf("Mark: %s", strings.TrimSpace(string(b)))
	}
	return nil
}
