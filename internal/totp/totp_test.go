package totp

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/pquerna/otp/totp"
)

func TestVerifyOnceAndSkew(t *testing.T) {
	key, err := Generate("test")
	if err != nil {
		t.Fatal(err)
	}
	v := New(key.Secret())
	now := time.Now()
	code, _ := totp.GenerateCode(key.Secret(), now)
	if !v.verifyAt(code, now) {
		t.Fatal("valid code rejected")
	}
	if v.verifyAt(code, now) {
		t.Fatal("replayed code accepted")
	}
	if v.verifyAt("000000", now.Add(time.Hour)) && v.verifyAt("111111", now.Add(time.Hour)) {
		t.Fatal("garbage accepted")
	}
	next, _ := totp.GenerateCode(key.Secret(), now.Add(30*time.Second))
	if !v.verifyAt(next, now) {
		t.Fatal("next-step code within skew rejected")
	}
}

func TestSaveLoad(t *testing.T) {
	key, _ := Generate("test")
	path := filepath.Join(t.TempDir(), "totp.key")
	if v, err := Load(path); v != nil || err != nil {
		t.Fatalf("missing key should be (nil, nil), got %v %v", v, err)
	}
	if err := Save(path, key); err != nil {
		t.Fatal(err)
	}
	v, err := Load(path)
	if err != nil || v == nil || v.secret != key.Secret() {
		t.Fatalf("round trip failed: %v", err)
	}
}
