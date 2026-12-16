package store

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Mark's agenda: the people Mark knows besides the owner. Role "" is a plain
// contact (Mark recognizes them and may write to them); with a role from the
// config they may also give Mark orders. It lives here, next to the audit log, and never
// in the config file or the repo.
const peopleSchema = `
CREATE TABLE IF NOT EXISTS people (
	id        INTEGER PRIMARY KEY,
	name      TEXT NOT NULL UNIQUE COLLATE NOCASE,
	phone     TEXT NOT NULL UNIQUE, -- canonical digits
	role      TEXT NOT NULL,
	suspended INTEGER NOT NULL DEFAULT 0,
	reason    TEXT NOT NULL DEFAULT '', -- why it was suspended
	added_at  INTEGER NOT NULL
);
`

// Person is someone in the agenda.
type Person struct {
	ID        int64
	Name      string
	Phone     string
	Role      string
	Suspended bool
	Reason    string
	Added     time.Time
	Onboarded time.Time // zero until the owner sends the onboarding
	GitHub    string    // their GitHub login ("" if unknown)
}

// ErrNoPerson is returned when the agenda has no such person.
var ErrNoPerson = errors.New("no such person in the agenda")

const personCols = `id, name, phone, role, suspended, reason, added_at, onboarded_at, github`

func scanPerson(row interface{ Scan(...any) error }) (Person, error) {
	var p Person
	var susp int
	var added, onboarded int64
	err := row.Scan(&p.ID, &p.Name, &p.Phone, &p.Role, &susp, &p.Reason, &added, &onboarded, &p.GitHub)
	if errors.Is(err, sql.ErrNoRows) {
		return p, ErrNoPerson
	}
	p.Suspended, p.Added, p.Onboarded = susp != 0, time.Unix(added, 0), unixOrZero(onboarded)
	return p, err
}

// AddPerson adds someone, or updates the role and phone of an existing name.
func (s *Store) AddPerson(name, phone, role string) (Person, error) {
	name = strings.TrimSpace(name)
	if name == "" || phone == "" {
		return Person{}, errors.New("name and phone are required")
	}
	_, err := s.db.Exec(`INSERT INTO people(name, phone, role, added_at) VALUES(?, ?, ?, ?)
		ON CONFLICT(name) DO UPDATE SET phone = excluded.phone, role = excluded.role`,
		name, phone, role, time.Now().Unix())
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return Person{}, fmt.Errorf("that number already belongs to someone else in the agenda")
		}
		return Person{}, err
	}
	return s.PersonByName(name)
}

// PersonByName finds someone by name (case-insensitive).
func (s *Store) PersonByName(name string) (Person, error) {
	return scanPerson(s.db.QueryRow(`SELECT `+personCols+` FROM people WHERE name = ?`, strings.TrimSpace(name)))
}

// SetGitHub saves someone's GitHub login.
func (s *Store) SetGitHub(id int64, login string) error {
	_, err := s.db.Exec(`UPDATE people SET github = ? WHERE id = ?`, strings.TrimSpace(login), id)
	return err
}

// PersonByID finds someone by id.
func (s *Store) PersonByID(id int64) (Person, error) {
	return scanPerson(s.db.QueryRow(`SELECT `+personCols+` FROM people WHERE id = ?`, id))
}

// PersonByPhone finds someone by canonical phone.
func (s *Store) PersonByPhone(phone string) (Person, error) {
	return scanPerson(s.db.QueryRow(`SELECT `+personCols+` FROM people WHERE phone = ?`, phone))
}

// People lists the agenda by name.
func (s *Store) People() ([]Person, error) {
	rows, err := s.db.Query(`SELECT ` + personCols + ` FROM people ORDER BY name COLLATE NOCASE`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Person
	for rows.Next() {
		p, err := scanPerson(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// SetRole changes someone's role.
func (s *Store) SetRole(name, role string) error {
	return s.updatePerson(`UPDATE people SET role = ? WHERE name = ?`, role, name)
}

// Suspend cuts someone off (reason is kept for the owner); resume with Unsuspend.
func (s *Store) Suspend(name, reason string) error {
	return s.updatePerson(`UPDATE people SET suspended = 1, reason = ? WHERE name = ?`, reason, name)
}

// SuspendAll cuts everyone off and returns how many were active.
func (s *Store) SuspendAll(reason string) (int, error) {
	res, err := s.db.Exec(`UPDATE people SET suspended = 1, reason = ? WHERE suspended = 0`, reason)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}

// Unsuspend gives someone their access back.
func (s *Store) Unsuspend(name string) error {
	return s.updatePerson(`UPDATE people SET suspended = 0, reason = '' WHERE name = ?`, name)
}

// RemovePerson deletes someone from the agenda.
func (s *Store) RemovePerson(name string) error {
	return s.updatePerson(`DELETE FROM people WHERE name = ?`, name)
}

func (s *Store) updatePerson(q string, args ...any) error {
	res, err := s.db.Exec(q, args...)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNoPerson
	}
	return nil
}

// KeysWithPrefix lists kv keys starting with prefix (without it).
func (s *Store) KeysWithPrefix(prefix string) ([]string, error) {
	rows, err := s.db.Query(`SELECT key FROM kv WHERE substr(key, 1, ?) = ? ORDER BY key`, len(prefix), prefix)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			return nil, err
		}
		out = append(out, strings.TrimPrefix(k, prefix))
	}
	return out, rows.Err()
}
