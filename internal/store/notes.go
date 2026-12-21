package store

import (
	"database/sql"
	"errors"
	"regexp"
	"strings"
	"time"
)

const notesSchema = `
CREATE TABLE IF NOT EXISTS notes (
	id      INTEGER PRIMARY KEY,
	ts      INTEGER NOT NULL,
	kind    TEXT NOT NULL,             -- todo | idea
	text    TEXT NOT NULL,
	tags    TEXT NOT NULL DEFAULT '',  -- space separated, without '#'
	urgent  INTEGER NOT NULL DEFAULT 0,
	source  TEXT NOT NULL,             -- whatsapp | voice | bar | console | claude
	origin  TEXT NOT NULL DEFAULT '',  -- the message the note came from
	done_at INTEGER
);
CREATE INDEX IF NOT EXISTS notes_open ON notes(done_at, ts);
`

// Note is a to-do or an idea the owner jotted down.
type Note struct {
	ID     int64     `json:"id"`
	Time   time.Time `json:"time"`
	Kind   string    `json:"kind"`
	Text   string    `json:"text"`
	Tags   []string  `json:"tags"`
	Urgent bool      `json:"urgent"`
	Source string    `json:"source"`
	Origin string    `json:"origin"`
	Done   bool      `json:"done"`
	DoneAt time.Time `json:"doneAt,omitzero"`
}

var tagRe = regexp.MustCompile(`(?:^|\s)#([\p{L}\p{N}_-]+)`)

// ParseNote reads the little syntax of "anota": #tags, !urgente (or !) and #idea.
func ParseNote(raw string) Note {
	n := Note{Kind: "todo"}
	text := raw
	for _, m := range tagRe.FindAllStringSubmatch(raw, -1) {
		tag := strings.ToLower(m[1])
		if tag == "idea" {
			n.Kind = "idea"
		} else {
			n.Tags = append(n.Tags, tag)
		}
		text = strings.Replace(text, "#"+m[1], "", 1)
	}
	for _, w := range []string{"!urgente", "!urgent", "!"} {
		if strings.Contains(text, w) {
			n.Urgent = true
			text = strings.ReplaceAll(text, w, "")
		}
	}
	n.Text = strings.Join(strings.Fields(text), " ")
	return n
}

// AddNote stores a note and returns it with its id.
func (s *Store) AddNote(n Note) (Note, error) {
	if n.Time.IsZero() {
		n.Time = time.Now()
	}
	if n.Kind == "" {
		n.Kind = "todo"
	}
	res, err := s.db.Exec(`INSERT INTO notes(ts, kind, text, tags, urgent, source, origin) VALUES(?, ?, ?, ?, ?, ?, ?)`,
		n.Time.Unix(), n.Kind, n.Text, strings.Join(n.Tags, " "), n.Urgent, n.Source, n.Origin)
	if err != nil {
		return n, err
	}
	n.ID, err = res.LastInsertId()
	return n, err
}

// Notes lists notes, open first (newest first), then the most recent done ones.
func (s *Store) Notes(includeDone bool, limit int) ([]Note, error) {
	q := `SELECT id, ts, kind, text, tags, urgent, source, origin, done_at FROM notes`
	if !includeDone {
		q += ` WHERE done_at IS NULL`
	}
	q += ` ORDER BY done_at IS NOT NULL, COALESCE(done_at, ts) DESC LIMIT ?`
	rows, err := s.db.Query(q, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Note
	for rows.Next() {
		var n Note
		var ts int64
		var tags string
		var done sql.NullInt64
		if err := rows.Scan(&n.ID, &ts, &n.Kind, &n.Text, &tags, &n.Urgent, &n.Source, &n.Origin, &done); err != nil {
			return nil, err
		}
		n.Time = time.Unix(ts, 0)
		n.Tags = strings.Fields(tags)
		if done.Valid {
			n.Done, n.DoneAt = true, time.Unix(done.Int64, 0)
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// EditNote replaces what a note says: its text, kind, tags and urgency.
func (s *Store) EditNote(id int64, n Note) error {
	n.Text = strings.Join(strings.Fields(n.Text), " ")
	if n.Kind != "idea" {
		n.Kind = "todo"
	}
	var tags []string
	for _, t := range n.Tags {
		if m := tagRe.FindStringSubmatch("#" + strings.TrimPrefix(t, "#")); m != nil {
			tags = append(tags, strings.ToLower(m[1]))
		}
	}
	if n.Text == "" {
		return errors.New("a note needs some text")
	}
	res, err := s.db.Exec(`UPDATE notes SET kind = ?, text = ?, tags = ?, urgent = ? WHERE id = ?`, n.Kind, n.Text, strings.Join(tags, " "), n.Urgent, id)
	if err != nil {
		return err
	}
	if c, _ := res.RowsAffected(); c == 0 {
		return ErrNoNote
	}
	return nil
}

// ErrNoNote is returned for an unknown note id.
var ErrNoNote = errors.New("no such note")

// SetNoteDone marks a note done or open again.
func (s *Store) SetNoteDone(id int64, done bool) error {
	var res sql.Result
	var err error
	if done {
		res, err = s.db.Exec(`UPDATE notes SET done_at = ? WHERE id = ?`, time.Now().Unix(), id)
	} else {
		res, err = s.db.Exec(`UPDATE notes SET done_at = NULL WHERE id = ?`, id)
	}
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNoNote
	}
	return nil
}

// DeleteNote removes a note.
func (s *Store) DeleteNote(id int64) error {
	res, err := s.db.Exec(`DELETE FROM notes WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNoNote
	}
	return nil
}
