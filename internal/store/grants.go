package store

import (
	"database/sql"
	"errors"
	"time"
)

// What each person may do (package grants), when the owner sent them the
// onboarding, and their authenticator. The secret itself lives in the vault.
const grantsSchema = `
CREATE TABLE IF NOT EXISTS person_grants (
	person_id INTEGER NOT NULL REFERENCES people(id) ON DELETE CASCADE,
	grant     TEXT NOT NULL, -- kind:target
	PRIMARY KEY (person_id, grant)
);
CREATE TABLE IF NOT EXISTS person_auth (
	person_id    INTEGER PRIMARY KEY REFERENCES people(id) ON DELETE CASCADE,
	state        TEXT NOT NULL,          -- pending | active | expired
	created_at   INTEGER NOT NULL,
	activated_at INTEGER NOT NULL DEFAULT 0,
	qr_chat      TEXT NOT NULL DEFAULT '', -- the message with the QR, deleted for everyone later
	qr_id        TEXT NOT NULL DEFAULT '',
	qr_sent_at   INTEGER NOT NULL DEFAULT 0
);
`

// Grants lists someone's permissions (kind:target), sorted.
func (s *Store) Grants(personID int64) ([]string, error) {
	rows, err := s.db.Query(`SELECT grant FROM person_grants WHERE person_id = ? ORDER BY grant`, personID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var g string
		if err := rows.Scan(&g); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// SetGrants replaces someone's permissions.
func (s *Store) SetGrants(personID int64, grants []string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM person_grants WHERE person_id = ?`, personID); err != nil {
		return err
	}
	for _, g := range grants {
		if _, err := tx.Exec(`INSERT OR IGNORE INTO person_grants(person_id, grant) VALUES(?, ?)`, personID, g); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// MarkOnboarded records that the owner sent someone the onboarding.
func (s *Store) MarkOnboarded(personID int64) error {
	_, err := s.db.Exec(`UPDATE people SET onboarded_at = ? WHERE id = ?`, time.Now().Unix(), personID)
	return err
}

// Auth is someone's authenticator state.
type Auth struct {
	PersonID  int64
	State     string // pending, active, expired; "" when never set up
	Created   time.Time
	Activated time.Time
	QRChat    string
	QRID      string
	QRSent    time.Time
}

// Auth states.
const (
	AuthPending = "pending"
	AuthActive  = "active"
	AuthExpired = "expired"
)

func unixOrZero(v int64) time.Time {
	if v == 0 {
		return time.Time{}
	}
	return time.Unix(v, 0)
}

func scanAuth(row interface{ Scan(...any) error }) (Auth, error) {
	var a Auth
	var created, activated, sent int64
	err := row.Scan(&a.PersonID, &a.State, &created, &activated, &a.QRChat, &a.QRID, &sent)
	if errors.Is(err, sql.ErrNoRows) {
		return a, nil
	}
	a.Created, a.Activated, a.QRSent = unixOrZero(created), unixOrZero(activated), unixOrZero(sent)
	return a, err
}

const authCols = `person_id, state, created_at, activated_at, qr_chat, qr_id, qr_sent_at`

// PersonAuth reads someone's authenticator state (State "" when none).
func (s *Store) PersonAuth(personID int64) (Auth, error) {
	a, err := scanAuth(s.db.QueryRow(`SELECT `+authCols+` FROM person_auth WHERE person_id = ?`, personID))
	a.PersonID = personID
	return a, err
}

// NewPersonAuth starts a new authenticator, pending until the person sends a code.
func (s *Store) NewPersonAuth(personID int64) error {
	_, err := s.db.Exec(`INSERT INTO person_auth(person_id, state, created_at) VALUES(?, 'pending', ?)
		ON CONFLICT(person_id) DO UPDATE SET state = 'pending', created_at = excluded.created_at, activated_at = 0, qr_chat = '', qr_id = '', qr_sent_at = 0`,
		personID, time.Now().Unix())
	return err
}

// SetAuthQR remembers the message that carries the QR.
func (s *Store) SetAuthQR(personID int64, chat, id string) error {
	_, err := s.db.Exec(`UPDATE person_auth SET qr_chat = ?, qr_id = ?, qr_sent_at = ? WHERE person_id = ?`, chat, id, time.Now().Unix(), personID)
	return err
}

// SetAuthQRIDs keeps only the QR messages still to delete (the 24 h count goes on).
func (s *Store) SetAuthQRIDs(personID int64, ids string) error {
	_, err := s.db.Exec(`UPDATE person_auth SET qr_id = ? WHERE person_id = ?`, ids, personID)
	return err
}

// ClearAuthQR forgets the QR message once it was deleted.
func (s *Store) ClearAuthQR(personID int64) error {
	_, err := s.db.Exec(`UPDATE person_auth SET qr_chat = '', qr_id = '' WHERE person_id = ?`, personID)
	return err
}

// SetAuthState moves the authenticator to active or expired.
func (s *Store) SetAuthState(personID int64, state string) error {
	var activated int64
	if state == AuthActive {
		activated = time.Now().Unix()
	}
	_, err := s.db.Exec(`UPDATE person_auth SET state = ?, activated_at = ? WHERE person_id = ?`, state, activated, personID)
	return err
}

// AuthsWithQR lists the authenticators whose QR message is still in a chat.
func (s *Store) AuthsWithQR() ([]Auth, error) {
	rows, err := s.db.Query(`SELECT ` + authCols + ` FROM person_auth WHERE qr_id != ''`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Auth
	for rows.Next() {
		a, err := scanAuth(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}
