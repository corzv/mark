package secret

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

var nameRe = regexp.MustCompile(`^[a-zA-Z0-9_.-]{1,64}$`)

// Vault is a directory of named secrets, each encrypted with Save.
type Vault struct{ dir string }

// OpenVault opens (creating if needed) a vault directory.
func OpenVault(dir string) (*Vault, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	return &Vault{dir: dir}, nil
}

// ValidName reports whether name can be used as a secret name.
func ValidName(name string) bool { return nameRe.MatchString(name) }

func (v *Vault) path(name string) (string, error) {
	if !ValidName(name) {
		return "", fmt.Errorf("invalid secret name %q (use letters, digits, _ . -)", name)
	}
	return filepath.Join(v.dir, name+".secret"), nil
}

// Set stores a secret.
func (v *Vault) Set(name, value string) error {
	p, err := v.path(name)
	if err != nil {
		return err
	}
	return Save(p, []byte(value))
}

// Get returns a secret; ErrNotFound if missing.
func (v *Vault) Get(name string) (string, error) {
	p, err := v.path(name)
	if err != nil {
		return "", err
	}
	raw, err := Load(p)
	if errors.Is(err, fs.ErrNotExist) {
		return "", fmt.Errorf("%w: %s", ErrNotFound, name)
	}
	return string(raw), err
}

// Delete removes a secret.
func (v *Vault) Delete(name string) error {
	p, err := v.path(name)
	if err != nil {
		return err
	}
	return os.Remove(p)
}

// Names lists stored secret names.
func (v *Vault) Names() ([]string, error) {
	entries, err := os.ReadDir(v.dir)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range entries {
		if n, ok := strings.CutSuffix(e.Name(), ".secret"); ok {
			out = append(out, n)
		}
	}
	sort.Strings(out)
	return out, nil
}

// ErrNotFound means the secret does not exist.
var ErrNotFound = errors.New("secret not found")
