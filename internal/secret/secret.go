// Package secret stores small secrets on disk. On Windows they are encrypted with
// DPAPI, so only the current Windows user on this machine can read them.
package secret

import (
	"errors"
	"os"
)

// Save encrypts data and writes it to path.
func Save(path string, data []byte) error {
	if len(data) == 0 {
		return errors.New("secret: empty data")
	}
	enc, err := protect(data)
	if err != nil {
		return err
	}
	return os.WriteFile(path, enc, 0o600)
}

// Load reads and decrypts the secret at path.
func Load(path string) ([]byte, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return unprotect(raw)
}
