package bridge

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"mark/internal/claude"
	"mark/internal/mcpserver"
	"mark/internal/selfupdate"
)

type fakeSelf struct {
	buildErr  error
	restarted chan selfupdate.State
	busy      func() bool
	wasBusy   bool
}

func (f *fakeSelf) Changes() string                                 { return "abc123 a change" }
func (f *fakeSelf) Build(context.Context, bool, func(string)) error { return f.buildErr }
func (f *fakeSelf) Swap() ([]string, error)                         { return []string{"mark.exe"}, nil }
func (f *fakeSelf) ReadConfig() (string, error)                     { return "a: b", nil }
func (f *fakeSelf) SetConfig(context.Context, string, string) error { return nil }
func (f *fakeSelf) ConfigPath() string                              { return "config.yaml" }
func (f *fakeSelf) Restart(what string, files []string, r *selfupdate.Resume) error {
	f.wasBusy = f.busy()
	f.restarted <- selfupdate.State{What: what, Files: files, Resume: r}
	return nil
}

func withSelf(t *testing.T) (*harness, *fakeSelf) {
	h := newHarness(t)
	f := &fakeSelf{restarted: make(chan selfupdate.State, 4), busy: func() bool { return h.b.Snapshot().Busy }}
	h.b.Self = f
	return h, f
}

// Mark installs its changes: the restart waits for the turn that asked, carries
// everything that changed, and that turn's origin gets the outcome.
func TestMarkUpdatesItself(t *testing.T) {
	h, f := withSelf(t)
	ctx := context.Background()
	h.b.submit("block") // a turn that goes on
	waitFor(t, "a turn", func() bool { return h.b.Snapshot().Busy })

	f.buildErr = errors.New("main.go:3: undefined: x")
	if _, err := h.b.UpdateMark(ctx, ""); err == nil || !strings.Contains(err.Error(), "undefined") {
		t.Fatal(err)
	}
	f.buildErr = nil
	if _, err := h.b.SetConfig(ctx, "terminal.shell", "pwsh"); err != nil {
		t.Fatal(err)
	}
	if _, err := h.b.UpdateMark(ctx, "check the button"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-f.restarted:
		t.Fatal("restarted in the middle of the turn")
	case <-time.After(1200 * time.Millisecond):
	}
	h.b.mu.Lock()
	gen := h.b.gen
	h.b.mu.Unlock()
	h.b.onEvent(gen, "k", claude.Event{Kind: claude.EventResult, Result: claude.Result{Text: "ok"}})
	st := <-f.restarted
	if f.wasBusy || st.What != "update" || len(st.Files) != 2 || st.Resume == nil || st.Resume.Origin != originWhatsApp || st.Resume.Text != "check the button" {
		t.Fatalf("%+v %+v", st, st.Resume)
	}

	// the next Mark goes on with it, in the same conversation
	st.Phase = selfupdate.Done
	h.run.last().mu.Lock()
	h.run.last().blocked = false
	h.run.last().mu.Unlock()
	h.b.Resumed(st)
	waitFor(t, "the task to go on", func() bool {
		out := h.msg.all()
		return strings.Contains(out, "check the button") && strings.Contains(out, "is done")
	})
}

func TestSelfChangesNeedTheOwner(t *testing.T) {
	h, _ := withSelf(t)
	for _, c := range []struct {
		tool string
		in   map[string]any
		code bool
		says string
	}{
		{mcpserver.UpdateTool, map[string]any{}, true, "a change"},
		{mcpserver.SetConfigTool, map[string]any{"setting": "terminal.shell", "value": "pwsh"}, false, "terminal.shell"},
		{mcpserver.SetConfigTool, map[string]any{"setting": "permissions.default", "value": "allow"}, true, "permissions.default"},
	} {
		done := make(chan bool, 1)
		go func() { ok, _, _ := h.b.Approve(context.Background(), c.tool, c.in); done <- ok }()
		waitFor(t, "an approval", func() bool { return len(h.b.Snapshot().Pending) == 1 })
		p := h.b.Snapshot().Pending[0]
		if p.NeedTOTP != c.code || !strings.Contains(p.Detail, c.says) {
			t.Errorf("%s %v: %+v", c.tool, c.in, p)
		}
		h.b.pending.RejectAll("test")
		if <-done {
			t.Error("went ahead")
		}
	}
}
