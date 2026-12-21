package bridge

import (
	"context"
	"fmt"
	"strings"
	"time"

	"mark/internal/claude"
	"mark/internal/pending"
	"mark/internal/store"
)

// noteText recognizes "anota …" (and "apunta …"): the rest is a note, not a task.
func noteText(text string) (string, bool) {
	t := strings.TrimSpace(text)
	lower := strings.ToLower(t)
	for _, w := range []string{"anota", "apunta", "anotar", "apuntar"} {
		if !strings.HasPrefix(lower, w) {
			continue
		}
		rest := t[len(w):]
		if rest == "" || !strings.ContainsRune(" :,.-", rune(rest[0])) {
			continue
		}
		rest = strings.TrimLeft(rest, " :,.-")
		rest = strings.TrimPrefix(strings.TrimPrefix(rest, "que "), "Que ")
		if rest = strings.TrimSpace(rest); rest != "" {
			return rest, true
		}
	}
	return "", false
}

// takeNote stores a note captured from a message. origin is the full message.
func (b *Bridge) takeNote(raw, source, origin string) (store.Note, error) {
	n := store.ParseNote(raw)
	n.Source, n.Origin = source, origin
	return b.Store.AddNote(n)
}

func noteAck(n store.Note) string {
	label := "📝 Anotado"
	if n.Kind == "idea" {
		label = "💡 Idea guardada"
	}
	s := label + ": " + n.Text
	if n.Urgent {
		s += " (urgente)"
	}
	return s
}

// tryNote saves "anota …" messages and answers where they came from.
func (b *Bridge) tryNote(text, source string, answer func(string)) bool {
	rest, ok := noteText(text)
	if !ok {
		return false
	}
	n, err := b.takeNote(rest, source, text)
	if err != nil {
		b.Log.Error("save note", "err", err)
		answer("⚠️ No pude guardar la nota: " + err.Error())
		return true
	}
	answer(noteAck(n))
	return true
}

// AddNote stores a note typed in Mark's window.
func (b *Bridge) AddNote(raw string) (store.Note, error) {
	return b.takeNote(raw, "console", raw)
}

// PendingView is an approval or question waiting on the owner.
type PendingView struct {
	ID       int       `json:"id"`
	Kind     string    `json:"kind"`
	Tool     string    `json:"tool,omitempty"`
	Detail   string    `json:"detail,omitempty"`
	Reason   string    `json:"reason,omitempty"`
	NeedTOTP bool      `json:"needTotp"`
	Question string    `json:"question,omitempty"`
	Options  []string  `json:"options,omitempty"`
	Created  time.Time `json:"created"`
	Expires  time.Time `json:"expires"`
}

// Snapshot is Mark's live state for its window.
type Snapshot struct {
	Paused      bool              `json:"paused"`
	Busy        bool              `json:"busy"`
	Live        bool              `json:"live"`
	Origin      string            `json:"origin,omitempty"`
	TurnStarted time.Time         `json:"turnStarted,omitzero"`
	Account     string            `json:"account"`
	OwnerAvatar string            `json:"ownerAvatar,omitempty"` // changes with the owner's picture; "" when there is none
	Accounts    []string          `json:"accounts"`
	Project     string            `json:"project"`
	ProjectDir  string            `json:"projectDir"`
	Projects    map[string]string `json:"projects"`
	FolderRepos map[string]int    `json:"folderRepos"` // git repositories right inside each work folder
	Session     string            `json:"session"`
	Rate        claude.RateLimit  `json:"rate"`
	TOTP        bool              `json:"totp"`
	BadCodes    int               `json:"badCodes"`
	MaxBadCodes int               `json:"maxBadCodes"`
	Tainted     bool              `json:"tainted"`
	Pending     []PendingView     `json:"pending"`
	ClaudePID   int               `json:"claudePid"`
}

// Snapshot reads the bridge's state.
func (b *Bridge) Snapshot() Snapshot {
	b.mu.Lock()
	s := Snapshot{
		Paused: b.paused, Busy: b.busy, Live: b.proc != nil, Account: b.account, Project: b.project,
		Rate: b.rate, TOTP: b.totpActive != nil, BadCodes: b.badCodes, MaxBadCodes: maxBadCodes, Tainted: b.tainted,
	}
	if b.turn != nil {
		s.Origin, s.TurnStarted = b.turn.origin, b.turn.started
	}
	if p, ok := b.proc.(interface{ PID() int }); ok {
		s.ClaudePID = p.PID()
	}
	b.mu.Unlock()
	s.ProjectDir, _ = b.cfg.ProjectDir(s.Project)
	s.OwnerAvatar = b.avatarVersion(b.ownerPerson())
	s.Projects = b.cfg.WorkFolders()
	s.FolderRepos = b.folderRepos(s.Projects)
	s.Accounts = b.cfg.AccountNames()
	if sid, _ := b.Store.Get(sessionKey(s.Account, s.Project)); sid != "" {
		s.Session = sid
	}
	for _, kind := range []pending.Kind{pending.Approval, pending.Question} {
		for _, it := range b.pending.List(kind) {
			v := PendingView{ID: it.ID, Kind: "approval", Tool: it.Tool, Detail: it.Detail, Reason: it.Reason,
				NeedTOTP: it.NeedTOTP, Question: it.Question, Options: it.Options, Created: it.Created,
				Expires: it.Created.Add(b.cfg.Permissions.Timeout)}
			if kind == pending.Question {
				v.Kind = "question"
			}
			s.Pending = append(s.Pending, v)
		}
	}
	return s
}

// Resolve answers an approval or question from Mark's window: si, no, a code, a
// number or free text. It reports whether something was waiting for it.
func (b *Bridge) Resolve(text string) bool {
	return b.tryResolve(strings.TrimSpace(text))
}

// NotesList implements mcpserver.Notes.
func (b *Bridge) NotesList(_ context.Context, includeDone bool) (string, error) {
	notes, err := b.Store.Notes(includeDone, 200)
	if err != nil {
		return "", err
	}
	if len(notes) == 0 {
		return "No notes.", nil
	}
	var sb strings.Builder
	for _, n := range notes {
		state := "open"
		if n.Done {
			state = "done"
		}
		fmt.Fprintf(&sb, "#%d [%s %s] %s", n.ID, n.Kind, state, n.Text)
		if n.Urgent {
			sb.WriteString(" (urgent)")
		}
		if len(n.Tags) > 0 {
			sb.WriteString(" tags: " + strings.Join(n.Tags, ", "))
		}
		fmt.Fprintf(&sb, " (%s, %s)\n", n.Source, n.Time.Format("2006-01-02 15:04"))
	}
	return sb.String(), nil
}

// NoteAdd implements mcpserver.Notes.
func (b *Bridge) NoteAdd(_ context.Context, text string) (string, error) {
	n, err := b.takeNote(text, "claude", text)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("Saved as #%d.", n.ID), nil
}

// NoteDone implements mcpserver.Notes.
func (b *Bridge) NoteDone(_ context.Context, id int64, done bool) (string, error) {
	if err := b.Store.SetNoteDone(id, done); err != nil {
		return "", err
	}
	if done {
		return fmt.Sprintf("#%d marked done.", id), nil
	}
	return fmt.Sprintf("#%d reopened.", id), nil
}
