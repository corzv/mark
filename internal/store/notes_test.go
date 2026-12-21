package store

import (
	"path/filepath"
	"testing"
	"time"
)

func TestParseNote(t *testing.T) {
	n := ParseNote("revisar logs de acordes #trabajo !urgente")
	if n.Text != "revisar logs de acordes" || n.Kind != "todo" || !n.Urgent || len(n.Tags) != 1 || n.Tags[0] != "trabajo" {
		t.Fatalf("got %+v", n)
	}
	if n := ParseNote("resumen diario a las 9 #idea"); n.Kind != "idea" || n.Text != "resumen diario a las 9" || len(n.Tags) != 0 {
		t.Fatalf("idea: got %+v", n)
	}
}

func TestNotesLifecycle(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	a, _ := st.AddNote(Note{Text: "uno", Source: "whatsapp"})
	b, _ := st.AddNote(Note{Text: "dos", Kind: "idea", Source: "bar"})
	if err := st.SetNoteDone(a.ID, true); err != nil {
		t.Fatal(err)
	}
	open, _ := st.Notes(false, 10)
	if len(open) != 1 || open[0].ID != b.ID {
		t.Fatalf("open notes: %+v", open)
	}
	all, _ := st.Notes(true, 10)
	if len(all) != 2 || !all[1].Done {
		t.Fatalf("all notes: %+v", all)
	}
	if err := st.DeleteNote(b.ID); err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteNote(b.ID); err != ErrNoNote {
		t.Fatalf("second delete: %v", err)
	}
}

// Claude reports a session's running total, so the day costs the growth.
func TestStatsSinceCountsSessionGrowth(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	yesterday := time.Now().Add(-30 * time.Hour).Unix()
	_, _ = st.db.Exec(`INSERT INTO runs(started_at, finished_at, account, project, session_id, prompt, status, cost_usd) VALUES(?, ?, 'a', 'p', 's1', 'x', 'ok', 0.50)`, yesterday, yesterday)
	for _, c := range []float64{0.70, 0.90} {
		id, _ := st.StartRun("a", "p", "s1", "", "whatsapp")
		_ = st.FinishRun(id, "y", "ok", "s1", c, "")
	}
	got, err := st.StatsSince(time.Now().Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if got.Turns != 2 || got.CostUSD < 0.399 || got.CostUSD > 0.401 {
		t.Fatalf("got %+v, want 2 turns and $0.40", got)
	}
}

func TestEditNote(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	n, _ := st.AddNote(Note{Text: "one", Tags: []string{"a"}, Source: "bar"})
	if err := st.EditNote(n.ID, Note{Text: " two!  words ", Kind: "idea", Tags: []string{"#Web", "bad tag", " "}, Urgent: true}); err != nil {
		t.Fatal(err)
	}
	all, _ := st.Notes(true, 10)
	if g := all[0]; g.Text != "two! words" || g.Kind != "idea" || !g.Urgent || len(g.Tags) != 2 || g.Tags[0] != "web" || g.Source != "bar" {
		t.Errorf("edited: %+v", g)
	}
	if err := st.EditNote(n.ID, Note{Text: " "}); err == nil {
		t.Error("an empty note was saved")
	}
	if err := st.EditNote(99, Note{Text: "x"}); err != ErrNoNote {
		t.Errorf("unknown note: %v", err)
	}
}
