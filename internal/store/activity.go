package store

import (
	"database/sql"
	"strings"
	"time"
)

// Run is one Claude turn with what happened in it, for the thread view.
type Run struct {
	ID       int64     `json:"id"`
	Started  time.Time `json:"started"`
	Finished time.Time `json:"finished,omitzero"`
	Status   string    `json:"status"`
	Origin   string    `json:"origin"`
	// Person is who asked, for someone of the agenda; "" is the owner.
	Person  string     `json:"person,omitempty"`
	Prompt  string     `json:"prompt"`
	CostUSD float64    `json:"cost"`
	Error   string     `json:"error,omitempty"`
	Tools   []ToolCall `json:"tools"`
	Replies []string   `json:"replies"`
}

// ToolCall is one tool use inside a run.
type ToolCall struct {
	Time  time.Time `json:"time"`
	Tool  string    `json:"tool"`
	Input string    `json:"input"`
}

// RecentRuns returns the latest runs, newest first, with their tool calls and the
// messages Mark sent while each one ran.
func (s *Store) RecentRuns(limit int) ([]Run, error) {
	rows, err := s.db.Query(`SELECT id, started_at, finished_at, status, origin, project, prompt, cost_usd, error
		FROM runs ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	var runs []Run
	for rows.Next() {
		var r Run
		var started int64
		var finished sql.NullInt64
		var cost sql.NullFloat64
		var errText sql.NullString
		var project string
		if err := rows.Scan(&r.ID, &started, &finished, &r.Status, &r.Origin, &project, &r.Prompt, &cost, &errText); err != nil {
			rows.Close()
			return nil, err
		}
		r.Started = time.Unix(started, 0)
		if finished.Valid {
			r.Finished = time.Unix(finished.Int64, 0)
		}
		r.CostUSD, r.Error = cost.Float64, errText.String
		if name, ok := strings.CutPrefix(project, "@"); ok && r.Origin == "delegate" {
			r.Person = name
		}
		runs = append(runs, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range runs {
		r := &runs[i]
		tr, err := s.db.Query(`SELECT ts, tool, input FROM tool_events WHERE run_id = ? ORDER BY id`, r.ID)
		if err != nil {
			return nil, err
		}
		for tr.Next() {
			var t ToolCall
			var ts int64
			if err := tr.Scan(&ts, &t.Tool, &t.Input); err != nil {
				tr.Close()
				return nil, err
			}
			t.Time = time.Unix(ts, 0)
			r.Tools = append(r.Tools, t)
		}
		tr.Close()
		end := r.Finished
		if end.IsZero() {
			end = time.Now()
		}
		// Each one's answers are in their own chat: the owner's, or that person's.
		q, args := `SELECT body FROM messages WHERE direction = 'out' AND ts >= ? AND ts <= ? ORDER BY id`, []any{r.Started.Unix(), end.Unix() + 1}
		if r.Person != "" {
			q = `SELECT body FROM contact_messages WHERE direction = 'out' AND ts >= ? AND ts <= ? AND name = ? COLLATE NOCASE ORDER BY id`
			args = append(args, r.Person)
		}
		mr, err := s.db.Query(q, args...)
		if err != nil {
			return nil, err
		}
		for mr.Next() {
			var body string
			if err := mr.Scan(&body); err != nil {
				mr.Close()
				return nil, err
			}
			r.Replies = append(r.Replies, body)
		}
		mr.Close()
	}
	return runs, nil
}

// DayStats sums the runs started since a moment.
type DayStats struct {
	Turns   int     `json:"turns"`
	CostUSD float64 `json:"cost"`
	AvgSecs float64 `json:"avgSecs"`
}

// StatsSince counts runs and their cost since t. Cost is per session and grows with
// every turn, so the day's cost is the sum of each session's growth.
func (s *Store) StatsSince(t time.Time) (DayStats, error) {
	var st DayStats
	var avg sql.NullFloat64
	err := s.db.QueryRow(`SELECT COUNT(*), AVG(finished_at - started_at) FROM runs WHERE started_at >= ?`, t.Unix()).Scan(&st.Turns, &avg)
	if err != nil {
		return st, err
	}
	st.AvgSecs = avg.Float64
	rows, err := s.db.Query(`SELECT started_at, COALESCE(session_id, ''), cost_usd FROM runs WHERE cost_usd IS NOT NULL ORDER BY id`)
	if err != nil {
		return st, err
	}
	defer rows.Close()
	// cost_usd is the session's running total, so a turn costs its growth over the
	// session's previous turn.
	prev := map[string]float64{}
	for rows.Next() {
		var started int64
		var sid string
		var cost float64
		if err := rows.Scan(&started, &sid, &cost); err != nil {
			return st, err
		}
		if started >= t.Unix() {
			if d := cost - prev[sid]; d > 0 {
				st.CostUSD += d
			}
		}
		prev[sid] = cost
	}
	return st, rows.Err()
}

// MessageCounts returns how many WhatsApp messages came in per minute over the last n minutes.
func (s *Store) MessageCounts(n int) ([]int, error) {
	return s.perMinute(`SELECT ts FROM messages WHERE ts >= ?`, n)
}

// ToolCounts returns how many tool calls ran per minute over the last n minutes.
func (s *Store) ToolCounts(n int) ([]int, error) {
	return s.perMinute(`SELECT ts FROM tool_events WHERE ts >= ?`, n)
}

func (s *Store) perMinute(q string, n int) ([]int, error) {
	now := time.Now().Unix()
	from := now - int64(n*60)
	rows, err := s.db.Query(q, from)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]int, n)
	for rows.Next() {
		var ts int64
		if err := rows.Scan(&ts); err != nil {
			return nil, err
		}
		i := int((ts - from) / 60)
		if i == n { // logged this very second
			i = n - 1
		}
		if i >= 0 && i < n {
			out[i]++
		}
	}
	return out, rows.Err()
}

// TurnsPerHour counts the runs started in each hour of the day that begins at day
// (local midnight).
func (s *Store) TurnsPerHour(day time.Time) ([]int, error) {
	rows, err := s.db.Query(`SELECT started_at FROM runs WHERE started_at >= ? AND started_at < ?`,
		day.Unix(), day.AddDate(0, 0, 1).Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]int, 24)
	for rows.Next() {
		var ts int64
		if err := rows.Scan(&ts); err != nil {
			return nil, err
		}
		out[time.Unix(ts, 0).In(day.Location()).Hour()]++
	}
	return out, rows.Err()
}

// MCPToolCounts returns how many of Mark's own MCP tools ran per minute over the last n minutes.
func (s *Store) MCPToolCounts(n int) ([]int, error) {
	return s.perMinute(`SELECT ts FROM tool_events WHERE ts >= ? AND tool LIKE 'mcp\_\_mark\_\_%' ESCAPE '\'`, n)
}
