package bridge

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"mark/internal/store"
	"mark/internal/wa"
)

// Profile pictures for the agenda in the window: the person's WhatsApp picture,
// else their GitHub avatar, else the window shows their initials. They are kept
// in Mark's data (avatars/), away from the person's own working folder, and
// asked for rarely: once a day, and when WhatsApp says the picture changed.

// PictureSource downloads WhatsApp profile pictures (wa.Client).
type PictureSource interface {
	ProfilePicture(ctx context.Context, phone, existingID string) ([]byte, string, error)
}

const (
	avatarEvery = 24 * time.Hour
	githubEvery = 7 * 24 * time.Hour
)

func (b *Bridge) avatarDir() string { return filepath.Join(b.cfg.DataDir, "avatars") }

func (b *Bridge) waAvatar(id int64) string {
	return filepath.Join(b.avatarDir(), strconv.FormatInt(id, 10)+".jpg")
}

func (b *Bridge) githubAvatar(id int64) string {
	return filepath.Join(b.avatarDir(), strconv.FormatInt(id, 10)+"-github.png")
}

func avatarKey(id int64) string { return "avatar-wa:" + strconv.FormatInt(id, 10) }

// OwnerName is how the window asks for the owner's own picture.
const OwnerName = "@me"

// ownerPerson stands for the owner, who is not in the agenda, where a picture is
// concerned: id 0, their number and the GitHub account gh is signed in with.
func (b *Bridge) ownerPerson() store.Person {
	return store.Person{Name: OwnerName, Phone: canonical(b.cfg.OwnerPhone), GitHub: b.grantsEnv().Owner.GitHub}
}

// avatarLoop refreshes everyone's picture a minute after starting, then daily.
func (b *Bridge) avatarLoop() {
	timer := time.NewTimer(time.Minute)
	defer timer.Stop()
	for {
		select {
		case <-b.root.Done():
			return
		case <-timer.C:
		}
		people, err := b.Store.People()
		if err == nil {
			for _, p := range append([]store.Person{b.ownerPerson()}, people...) {
				b.refreshAvatar(p)
				select { // gently: WhatsApp limits how often it's asked
				case <-b.root.Done():
					return
				case <-time.After(3 * time.Second):
				}
			}
		}
		timer.Reset(avatarEvery)
	}
}

// PictureChanged is WhatsApp telling that someone changed or removed their picture.
func (b *Bridge) PictureChanged(phone string) {
	p, err := b.Store.PersonByPhone(phone)
	if err != nil {
		if canonical(phone) != canonical(b.cfg.OwnerPhone) {
			return
		}
		p = b.ownerPerson()
	}
	_ = b.Store.Set(avatarKey(p.ID), "") // ask for the new one, whatever we had
	b.refreshAvatar(p)
}

// refreshAvatar downloads someone's WhatsApp picture when it changed.
func (b *Bridge) refreshAvatar(p store.Person) {
	src, ok := b.Messenger.(PictureSource)
	if !ok {
		return
	}
	file := b.waAvatar(p.ID)
	existing, _ := b.Store.Get(avatarKey(p.ID))
	if _, err := os.Stat(file); err != nil && existing != "none" {
		existing = ""
	}
	if existing == "none" {
		existing = ""
	}
	ctx, cancel := context.WithTimeout(b.root, 30*time.Second)
	defer cancel()
	data, id, err := src.ProfilePicture(ctx, p.Phone, existing)
	switch {
	case errors.Is(err, wa.ErrNoPicture):
		_ = os.Remove(file)
		_ = b.Store.Set(avatarKey(p.ID), "none")
		return
	case err != nil:
		b.Log.Debug("profile picture", "person", p.Name, "err", err)
		return
	case data == nil:
		return // unchanged
	}
	if err := os.MkdirAll(b.avatarDir(), 0o700); err != nil {
		return
	}
	if err := writeFileAtomic(file, data); err != nil {
		b.Log.Warn("profile picture not saved", "person", p.Name, "err", err)
		return
	}
	_ = b.Store.Set(avatarKey(p.ID), id)
}

// Avatar is the picture to show for someone: WhatsApp's, else GitHub's
// (downloaded once a week); os.ErrNotExist when there is none.
func (b *Bridge) Avatar(name string) (string, error) {
	p, err := b.Store.PersonByName(name)
	if name == OwnerName {
		p, err = b.ownerPerson(), nil
	}
	if err != nil {
		return "", os.ErrNotExist
	}
	if file := b.waAvatar(p.ID); fileExists(file) {
		return file, nil
	}
	if p.GitHub == "" {
		return "", os.ErrNotExist
	}
	file := b.githubAvatar(p.ID)
	if st, err := os.Stat(file); err == nil && time.Since(st.ModTime()) < githubEvery {
		return file, nil
	}
	if err := b.fetchGitHubAvatar(p.GitHub, file); err != nil {
		if fileExists(file) {
			return file, nil // an old one beats none
		}
		return "", os.ErrNotExist
	}
	return file, nil
}

// avatarVersion changes whenever the picture to show does, so the window reloads it.
func (b *Bridge) avatarVersion(p store.Person) string {
	for i, f := range []string{b.waAvatar(p.ID), b.githubAvatar(p.ID)} {
		if st, err := os.Stat(f); err == nil {
			return "wg"[i:i+1] + strconv.FormatInt(st.ModTime().UnixNano(), 36)
		}
	}
	if p.GitHub != "" {
		return "gh-" + p.GitHub
	}
	return ""
}

// githubAvatarURL is where GitHub serves a user's avatar (a var, for tests).
var githubAvatarURL = func(login string) string { return "https://github.com/" + login + ".png?size=160" }

func (b *Bridge) fetchGitHubAvatar(login, file string) error {
	ctx, cancel := context.WithTimeout(b.root, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, githubAvatarURL(login), nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("github avatar: HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return err
	}
	return writeFileAtomic(file, data)
}

func writeFileAtomic(path string, data []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func fileExists(p string) bool { _, err := os.Stat(p); return err == nil }
