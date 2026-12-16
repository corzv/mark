// Package totp verifies authenticator-app codes for critical approvals.
package totp

import (
	"errors"
	"io/fs"
	"strings"
	"sync"
	"time"

	"github.com/pquerna/otp"
	"github.com/pquerna/otp/totp"

	"mark/internal/secret"
)

const period = 30

// Verifier checks 6-digit codes and rejects reuse of an already accepted code.
type Verifier struct {
	secret   string
	mu       sync.Mutex
	lastStep int64
}

// Generate creates a new TOTP key for the authenticator app.
func Generate(account string) (*otp.Key, error) {
	return totp.Generate(totp.GenerateOpts{Issuer: "Mark", AccountName: account, Period: period})
}

// Save stores the key's secret encrypted at path.
func Save(path string, key *otp.Key) error {
	return secret.Save(path, []byte(key.Secret()))
}

// Load reads the verifier from path. It returns (nil, nil) when no key is enrolled.
func Load(path string) (*Verifier, error) {
	raw, err := secret.Load(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return New(string(raw)), nil
}

// New builds a verifier from a base32 secret.
func New(secret string) *Verifier { return &Verifier{secret: secret} }

// Verify accepts a code for the current step or one step either side, once.
func (v *Verifier) Verify(code string) bool {
	return v.verifyAt(code, time.Now())
}

// Reused reports whether code is right but was already accepted (a second action
// within the same 30 seconds): not a wrong code, just a spent one.
func (v *Verifier) Reused(code string) bool {
	code = strings.TrimSpace(code)
	now := time.Now()
	v.mu.Lock()
	defer v.mu.Unlock()
	for _, skew := range []int64{0, -1} {
		t := now.Add(time.Duration(skew*period) * time.Second)
		if t.Unix()/period > v.lastStep {
			continue
		}
		ok, err := totp.ValidateCustom(code, v.secret, t, totp.ValidateOpts{
			Period: period, Skew: 0, Digits: otp.DigitsSix, Algorithm: otp.AlgorithmSHA1,
		})
		if err == nil && ok {
			return true
		}
	}
	return false
}

func (v *Verifier) verifyAt(code string, now time.Time) bool {
	code = strings.TrimSpace(code)
	if len(code) != 6 {
		return false
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	for _, skew := range []int64{0, -1, 1} {
		t := now.Add(time.Duration(skew*period) * time.Second)
		step := t.Unix() / period
		if step <= v.lastStep {
			continue
		}
		ok, err := totp.ValidateCustom(code, v.secret, t, totp.ValidateOpts{
			Period: period, Skew: 0, Digits: otp.DigitsSix, Algorithm: otp.AlgorithmSHA1,
		})
		if err == nil && ok {
			v.lastStep = step
			return true
		}
	}
	return false
}
