package store

import (
	"path/filepath"
	"testing"
	"time"
)

func TestTurnsPerHourAndMCPCounts(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	now := time.Now()
	day := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	at := func(h int) int64 { return day.Add(time.Duration(h)*time.Hour + 5*time.Minute).Unix() }
	for _, ts := range []int64{at(9), at(9), at(14), day.Add(-time.Hour).Unix()} {
		if _, err := st.DB().Exec(`INSERT INTO runs(started_at, account, project, session_id, prompt, origin) VALUES(?, 'a', 'p', 's', 'x', 'bar')`, ts); err != nil {
			t.Fatal(err)
		}
	}
	hours, err := st.TurnsPerHour(day)
	if err != nil {
		t.Fatal(err)
	}
	if len(hours) != 24 || hours[9] != 2 || hours[14] != 1 || hours[23] != 0 {
		t.Fatalf("hours: %v", hours)
	}

	id, _ := st.StartRun("a", "p", "s", "x", "bar")
	for _, tool := range []string{"mcp__mark__send_message", "mcp__mark__show_on_screen", "Bash", "mcp__other__x"} {
		if err := st.LogTool(id, tool, "{}"); err != nil {
			t.Fatal(err)
		}
	}
	counts, err := st.MCPToolCounts(60)
	if err != nil {
		t.Fatal(err)
	}
	sum := 0
	for _, c := range counts {
		sum += c
	}
	if len(counts) != 60 || sum != 2 {
		t.Fatalf("mcp counts: %v (sum %d)", counts, sum)
	}
}
