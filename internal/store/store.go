// Package store keeps Mark's local state and audit log in SQLite.
package store

import (
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite" // pure-Go SQLite driver, registered as "sqlite"
)

// Store wraps Mark's SQLite database.
type Store struct {
	db *sql.DB
}

// DSN builds a modernc SQLite DSN with the pragmas Mark relies on.
func DSN(path string) string {
	return path + "?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)"
}

const schema = `
CREATE TABLE IF NOT EXISTS kv (
	key   TEXT PRIMARY KEY,
	value TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS messages (
	id        INTEGER PRIMARY KEY,
	ts        INTEGER NOT NULL,
	direction TEXT    NOT NULL, -- in | out
	body      TEXT    NOT NULL
);
CREATE TABLE IF NOT EXISTS runs (
	id          INTEGER PRIMARY KEY,
	started_at  INTEGER NOT NULL,
	finished_at INTEGER,
	account     TEXT NOT NULL,
	project     TEXT NOT NULL,
	session_id  TEXT,
	prompt      TEXT NOT NULL,
	status      TEXT NOT NULL DEFAULT 'running', -- running | ok | error | killed
	cost_usd    REAL,
	error       TEXT
);
CREATE TABLE IF NOT EXISTS tool_events (
	id     INTEGER PRIMARY KEY,
	run_id INTEGER NOT NULL REFERENCES runs(id),
	ts     INTEGER NOT NULL,
	tool   TEXT NOT NULL,
	input  TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS tool_events_run ON tool_events(run_id);
CREATE TABLE IF NOT EXISTS contact_messages (
	id        INTEGER PRIMARY KEY,
	ts        INTEGER NOT NULL,
	direction TEXT NOT NULL, -- in | out
	phone     TEXT NOT NULL,
	name      TEXT NOT NULL,
	body      TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS contact_messages_phone ON contact_messages(phone, ts);
`

// Open opens (and migrates) the database at path.
func Open(path string) (*Store, error) {
	db, err := sql.Open("sqlite", DSN(path))
	if err != nil {
		return nil, fmt.Errorf("open store: %w", err)
	}
	db.SetMaxOpenConns(1) // SQLite: one writer; keeps ordering simple
	if _, err := db.Exec(schema + notesSchema + peopleSchema + grantsSchema); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrate store: %w", err)
	}
	// runs.origin came later: where the owner started the task (whatsapp, bar, desktop).
	if _, err := db.Exec(`ALTER TABLE runs ADD COLUMN origin TEXT NOT NULL DEFAULT ''`); err != nil && !strings.Contains(err.Error(), "duplicate column") {
		db.Close()
		return nil, fmt.Errorf("migrate store: %w", err)
	}
	// people.github came with per-organization permissions.
	if _, err := db.Exec(`ALTER TABLE people ADD COLUMN github TEXT NOT NULL DEFAULT ''`); err != nil && !strings.Contains(err.Error(), "duplicate column") {
		db.Close()
		return nil, fmt.Errorf("migrate store: %w", err)
	}
	// people.onboarded_at came with per-person permissions.
	if _, err := db.Exec(`ALTER TABLE people ADD COLUMN onboarded_at INTEGER NOT NULL DEFAULT 0`); err != nil && !strings.Contains(err.Error(), "duplicate column") {
		db.Close()
		return nil, fmt.Errorf("migrate store: %w", err)
	}
	// Runs left as "running" belong to a previous process that died.
	if _, err := db.Exec(`UPDATE runs SET status = 'error', error = 'mark restarted' WHERE status = 'running'`); err != nil {
		db.Close()
		return nil, err
	}
	return &Store{db: db}, nil
}

// OpenReadOnly opens the database without migrating or touching it, for Mark's
// hook, which runs while Mark itself has it open.
func OpenReadOnly(path string) (*Store, error) {
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path)+"?mode=ro&_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err := db.Ping(); err != nil {
		db.Close()
		return nil, err
	}
	return &Store{db: db}, nil
}

// DB exposes the underlying database (tests, maintenance).
func (s *Store) DB() *sql.DB { return s.db }

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

// Get returns a stored value, or "" if missing.
func (s *Store) Get(key string) (string, error) {
	var v string
	err := s.db.QueryRow(`SELECT value FROM kv WHERE key = ?`, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return v, err
}

// Set stores a value.
func (s *Store) Set(key, value string) error {
	_, err := s.db.Exec(`INSERT INTO kv(key, value) VALUES(?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, value)
	return err
}

// Delete removes a value.
func (s *Store) Delete(key string) error {
	_, err := s.db.Exec(`DELETE FROM kv WHERE key = ?`, key)
	return err
}

// LogMessage records a WhatsApp message in or out.
func (s *Store) LogMessage(direction, body string) error {
	_, err := s.db.Exec(`INSERT INTO messages(ts, direction, body) VALUES(?, ?, ?)`, time.Now().Unix(), direction, body)
	return err
}

// StartRun records the start of a Claude run and returns its id.
func (s *Store) StartRun(account, project, sessionID, prompt, origin string) (int64, error) {
	res, err := s.db.Exec(`INSERT INTO runs(started_at, account, project, session_id, prompt, origin) VALUES(?, ?, ?, ?, ?, ?)`,
		time.Now().Unix(), account, project, sessionID, prompt, origin)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// SetRunPrompt updates a running turn's prompt, so the window shows it while Claude works.
func (s *Store) SetRunPrompt(id int64, prompt string) error {
	_, err := s.db.Exec(`UPDATE runs SET prompt = ? WHERE id = ?`, prompt, id)
	return err
}

// FinishRun records the outcome of a Claude run (a turn) and the full prompt it received.
func (s *Store) FinishRun(id int64, prompt, status, sessionID string, costUSD float64, errText string) error {
	_, err := s.db.Exec(`UPDATE runs SET finished_at = ?, prompt = ?, status = ?, session_id = COALESCE(NULLIF(?, ''), session_id), cost_usd = ?, error = NULLIF(?, '') WHERE id = ?`,
		time.Now().Unix(), prompt, status, sessionID, costUSD, errText, id)
	return err
}

// LogTool records a tool call made during a run.
func (s *Store) LogTool(runID int64, tool, input string) error {
	_, err := s.db.Exec(`INSERT INTO tool_events(run_id, ts, tool, input) VALUES(?, ?, ?, ?)`, runID, time.Now().Unix(), tool, input)
	return err
}

// ContactMessage is a message exchanged with someone other than the owner.
type ContactMessage struct {
	Time      time.Time `json:"time"`
	Direction string    `json:"direction"` // in | out
	Phone     string    `json:"phone"`
	Name      string    `json:"name"`
	Body      string    `json:"body"`
}

// LogContactMessage records a message to or from a third party.
func (s *Store) LogContactMessage(direction, phone, name, body string) error {
	_, err := s.db.Exec(`INSERT INTO contact_messages(ts, direction, phone, name, body) VALUES(?, ?, ?, ?, ?)`,
		time.Now().Unix(), direction, phone, name, body)
	return err
}

// RecentContactMessages returns the latest messages, oldest first; phone "" means everyone.
func (s *Store) RecentContactMessages(phone string, limit int) ([]ContactMessage, error) {
	rows, err := s.db.Query(`SELECT ts, direction, phone, name, body FROM (
		SELECT * FROM contact_messages WHERE (? = '' OR phone = ?) ORDER BY id DESC LIMIT ?
	) ORDER BY ts, id`, phone, phone, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ContactMessage
	for rows.Next() {
		var m ContactMessage
		var ts int64
		if err := rows.Scan(&ts, &m.Direction, &m.Phone, &m.Name, &m.Body); err != nil {
			return nil, err
		}
		m.Time = time.Unix(ts, 0)
		out = append(out, m)
	}
	return out, rows.Err()
}
