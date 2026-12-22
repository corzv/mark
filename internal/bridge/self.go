package bridge

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"mark/internal/claude"
	"mark/internal/mcpserver"
	"mark/internal/selfupdate"
)

// Self is Mark seen from outside: what changes and restarts it.
type Self interface {
	Changes() string // what an update would install
	Build(ctx context.Context, tests bool, say func(string)) error
	Swap() (replaced []string, err error)
	ReadConfig() (string, error)
	SetConfig(ctx context.Context, setting, value string) error
	ConfigPath() string
	// Restart ends this Mark and brings up the next one; replaced goes back to
	// what it was if that one does not start.
	Restart(what string, replaced []string, r *selfupdate.Resume) error
}

// selfChange is a change waiting for the tasks in progress to end.
type selfChange struct {
	what     string
	replaced []string
	resume   *selfupdate.Resume
	waiting  bool
}

var errNoSelf = errors.New("this Mark can't change itself")

// RestartMark implements mcpserver.Self.
func (b *Bridge) RestartMark(_ context.Context, then string) (string, error) {
	if err := b.restartSoon("restart", nil, then, true); err != nil {
		return "", err
	}
	return "Mark restarts as soon as your turn ends. End it now, without saying it is done: you will be told how it went, here.", nil
}

// UpdateMark implements mcpserver.Self.
func (b *Bridge) UpdateMark(ctx context.Context, then string) (string, error) {
	if err := b.update(ctx); err != nil {
		return "", err
	}
	if err := b.restartSoon("update", nil, then, true); err != nil {
		return "", err
	}
	return "Built, tested and in place. Mark restarts as soon as your turn ends. End it now, without saying it is done: you will be told how it went, here.", nil
}

// Restart starts Mark again for the window, or for `mark update` once the new
// one is in place.
func (b *Bridge) Restart(what string, replaced []string) error {
	return b.restartSoon(what, replaced, "", false)
}

// Update builds and installs Mark for the window, and restarts it.
func (b *Bridge) Update(ctx context.Context) error {
	if err := b.update(ctx); err != nil {
		return err
	}
	return b.restartSoon("update", nil, "", false)
}

func (b *Bridge) update(ctx context.Context) error {
	if b.Self == nil {
		return errNoSelf
	}
	if !b.selfMu.TryLock() {
		return errors.New("an update is already being built")
	}
	defer b.selfMu.Unlock()
	err := b.Self.Build(ctx, true, func(s string) { b.Log.Info("update", "step", s) })
	if err != nil {
		return err
	}
	replaced, err := b.Self.Swap()
	if err != nil {
		return err
	}
	b.mu.Lock()
	b.noteChangeLocked("update", replaced)
	b.mu.Unlock()
	return nil
}

func (b *Bridge) noteChangeLocked(what string, replaced []string) {
	if b.change == nil {
		b.change = &selfChange{}
	}
	if b.change.what == "" || what == "update" {
		b.change.what = what
	}
	for _, f := range replaced {
		if !slices.Contains(b.change.replaced, f) {
			b.change.replaced = append(b.change.replaced, f)
		}
	}
}

// restartSoon restarts Mark when nothing is running. asked: Claude did, in the
// current task, and the next Mark tells it how it went.
func (b *Bridge) restartSoon(what string, replaced []string, then string, asked bool) error {
	if b.Self == nil {
		return errNoSelf
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.noteChangeLocked(what, replaced)
	c := b.change
	if asked {
		origin := originWhatsApp
		if b.turn != nil {
			origin = b.turn.origin
		}
		c.resume = &selfupdate.Resume{Origin: origin, Text: then}
	}
	if !c.waiting {
		c.waiting = true
		go b.restartWhenIdle(c)
	}
	return nil
}

func (b *Bridge) restartWhenIdle(c *selfChange) {
	began := time.Now()
	for idle := 0; idle < 3; { // a message on its way out, a turn right behind another
		select {
		case <-b.root.Done():
			return
		case <-time.After(200 * time.Millisecond):
		}
		b.mu.Lock()
		busy := b.busy
		b.mu.Unlock()
		b.dmu.Lock()
		for _, d := range b.dsess {
			// People's tasks are waited for, though not for ever.
			busy = busy || d.busy && time.Since(began) < 10*time.Minute
		}
		b.dmu.Unlock()
		if idle++; busy {
			idle = 0
		}
	}
	b.mu.Lock()
	b.change = nil
	b.mu.Unlock()
	b.sendMu.Lock() // what is being said goes out first
	b.sendMu.Unlock()
	if err := b.Self.Restart(c.what, c.replaced, c.resume); err != nil {
		b.Log.Error("restart", "err", err)
		origin := originWhatsApp
		if c.resume != nil {
			origin = c.resume.Origin
		}
		b.out(origin, "error", "⚠️ No pude reiniciarme: "+claude.Truncate(err.Error(), 300))
	}
}

// Resumed goes on, in the new Mark, with what the previous one left.
func (b *Bridge) Resumed(st selfupdate.State) {
	if st.Resume == nil {
		return
	}
	origin := st.Resume.Origin
	ok := st.Phase == selfupdate.Done || st.Phase == selfupdate.Restarting
	if ok && st.Resume.Text == "" {
		b.out(origin, "note", "✅ Ya reinicié, con los cambios puestos.")
		return
	}
	var sb strings.Builder
	sb.WriteString("[Mark, not the user] ")
	if ok {
		fmt.Fprintf(&sb, "The %s you asked for is done: this is the new Mark.", st.What)
	} else {
		fmt.Fprintf(&sb, "The %s you asked for did not work and the previous version is back: %s\nThe last lines of the log (%s) may say why.", st.What, st.Error, "mark.log.1")
	}
	if st.Resume.Text != "" {
		sb.WriteString("\nWhat you left to do: " + st.Resume.Text)
	}
	sb.WriteString("\nTell the user how it went in a line.")
	b.submitFrom(sb.String(), origin)
}

// ReadConfig implements mcpserver.Self.
func (b *Bridge) ReadConfig(context.Context) (string, error) {
	if b.Self == nil {
		return "", errNoSelf
	}
	return b.Self.ReadConfig()
}

// SetConfig implements mcpserver.Self.
func (b *Bridge) SetConfig(ctx context.Context, setting, value string) (string, error) {
	if b.Self == nil {
		return "", errNoSelf
	}
	if err := b.Self.SetConfig(ctx, setting, value); err != nil {
		return "", err
	}
	b.mu.Lock()
	b.noteChangeLocked("config", []string{b.Self.ConfigPath()})
	b.mu.Unlock()
	return "Saved. It applies after restart_mark; make any other change first.", nil
}

// selfDetail describes a change to Mark itself for its approval.
func (b *Bridge) selfDetail(tool string, input map[string]any) string {
	switch tool {
	case mcpserver.UpdateTool:
		if b.Self != nil {
			return "Instalarme desde mi código:\n" + claude.Truncate(b.Self.Changes(), 900)
		}
	case mcpserver.SetConfigTool:
		setting, _ := input["setting"].(string)
		value, _ := input["value"].(string)
		if strings.TrimSpace(value) == "" {
			return "Quitar *" + setting + "* de mi configuración"
		}
		return "Poner *" + setting + "* en mi configuración:\n" + claude.Truncate(value, 900)
	}
	return toolDetail(tool, input)
}
