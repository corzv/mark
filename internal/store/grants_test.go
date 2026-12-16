package store

import (
	"path/filepath"
	"testing"
)

func TestGrantsAuthAndReadOnly(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mark.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	p, err := s.AddPerson("Sam", "525512345678", "")
	if err != nil {
		t.Fatal(err)
	}
	if !p.Onboarded.IsZero() {
		t.Fatal("new people are not onboarded")
	}
	if err := s.SetGrants(p.ID, []string{"cli:gh", "mcp:admin", "cli:gh"}); err != nil {
		t.Fatal(err)
	}
	if err := s.MarkOnboarded(p.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.NewPersonAuth(p.ID); err != nil {
		t.Fatal(err)
	}
	_ = s.SetAuthQR(p.ID, "chat", "id1")

	// Mark's hook reads the same database while Mark has it open.
	ro, err := OpenReadOnly(path)
	if err != nil {
		t.Fatal(err)
	}
	defer ro.Close()
	g, err := ro.Grants(p.ID)
	if err != nil || len(g) != 2 || g[0] != "cli:gh" {
		t.Fatalf("grants: %v %v", g, err)
	}
	q, err := ro.PersonByName("sam")
	if err != nil || q.Onboarded.IsZero() {
		t.Fatalf("onboarded: %+v %v", q, err)
	}
	if err := ro.SetGrants(p.ID, nil); err == nil {
		t.Fatal("the read-only store wrote")
	}
	if a, _ := s.PersonAuth(p.ID); a.State != AuthPending || a.QRID != "id1" {
		t.Fatalf("auth: %+v", a)
	}
	if list, _ := s.AuthsWithQR(); len(list) != 1 {
		t.Fatal("qr not listed")
	}
	_ = s.SetAuthState(p.ID, AuthActive)
	_ = s.ClearAuthQR(p.ID)
	if a, _ := s.PersonAuth(p.ID); a.State != AuthActive || a.Activated.IsZero() || a.QRID != "" {
		t.Fatalf("auth: %+v", a)
	}
	if err := s.RemovePerson("Sam"); err != nil {
		t.Fatal(err)
	}
	if g, _ := s.Grants(p.ID); len(g) != 0 {
		t.Fatal("grants survived the person")
	}
}
