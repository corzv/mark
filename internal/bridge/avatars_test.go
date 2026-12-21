package bridge

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"mark/internal/wa"
)

type picMessenger struct {
	Messenger
	data  []byte
	id    string
	err   error
	asked []string // existing ids it was asked with
}

func (m *picMessenger) ProfilePicture(_ context.Context, _ string, existing string) ([]byte, string, error) {
	m.asked = append(m.asked, existing)
	if m.err != nil {
		return nil, "", m.err
	}
	if existing == m.id {
		return nil, existing, nil
	}
	return m.data, m.id, nil
}

func TestAvatars(t *testing.T) {
	h := newTeamHarness(t)
	pic := &picMessenger{Messenger: h.b.Messenger, data: []byte("\xff\xd8\xff\xe0 jpeg"), id: "p1"}
	h.b.Messenger = pic
	p, _ := h.b.Store.AddPerson("Sam", "525512345678", "")

	// No picture and no GitHub user: nothing to show (the window uses initials).
	if _, err := h.b.Avatar("Sam"); err == nil {
		t.Fatal("no picture yet")
	}
	h.b.refreshAvatar(p)
	path, err := h.b.Avatar("Sam")
	if err != nil || path != h.b.waAvatar(p.ID) {
		t.Fatalf("whatsapp picture: %q %v", path, err)
	}
	v1 := h.b.avatarVersion(p)
	// Unchanged: asked with the id it has, nothing downloaded again.
	h.b.refreshAvatar(p)
	if pic.asked[len(pic.asked)-1] != "p1" {
		t.Fatalf("asked with %v", pic.asked)
	}
	// Hidden or removed: the saved one goes away.
	pic.err = wa.ErrNoPicture
	h.b.PictureChanged("525512345678")
	if _, err := os.Stat(h.b.waAvatar(p.ID)); err == nil {
		t.Fatal("a removed picture must be deleted")
	}

	// Then GitHub's avatar, when they have a user.
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("\x89PNG\r\n\x1a\n png")) }))
	defer gh.Close()
	old := githubAvatarURL
	githubAvatarURL = func(login string) string { return gh.URL + "/" + login + ".png" }
	defer func() { githubAvatarURL = old }()
	_ = h.b.Store.SetGitHub(p.ID, "sam-dev")
	p, _ = h.b.Store.PersonByName("Sam")
	if path, err := h.b.Avatar("Sam"); err != nil || path != h.b.githubAvatar(p.ID) {
		t.Fatalf("github avatar: %q %v", path, err)
	}
	if v2 := h.b.avatarVersion(p); v2 == "" || v2 == v1 {
		t.Fatalf("version %q", v2)
	}

	// Removing the person removes their pictures.
	if _, err := h.b.RemovePerson("Sam"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(h.b.githubAvatar(p.ID)); err == nil {
		t.Fatal("pictures must go with the person")
	}
}

// The owner is not in the agenda, but has a picture too.
func TestOwnerAvatar(t *testing.T) {
	h := newTeamHarness(t)
	pic := &picMessenger{Messenger: h.b.Messenger, data: []byte("\xff\xd8\xff\xe0 jpeg"), id: "o1"}
	h.b.Messenger = pic
	if v := h.b.Snapshot().OwnerAvatar; strings.HasPrefix(v, "w") {
		t.Fatalf("no WhatsApp picture yet: %q", v)
	}
	h.b.PictureChanged(h.b.cfg.OwnerPhone)
	if path, err := h.b.Avatar(OwnerName); err != nil || path != h.b.waAvatar(0) {
		t.Fatalf("owner's picture: %q %v", path, err)
	}
	if v := h.b.Snapshot().OwnerAvatar; !strings.HasPrefix(v, "w") {
		t.Fatalf("the window must know there is a picture: %q", v)
	}
	pic.asked = nil
	h.b.PictureChanged("5219999999999") // a stranger's changes nothing
	if len(pic.asked) != 0 {
		t.Fatalf("asked for a stranger's: %v", pic.asked)
	}
}
