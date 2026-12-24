package private

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestProtectedRoundTripAndTamper(t *testing.T) {
	path := filepath.Join(t.TempDir(), "secret.dpapi")
	original := map[string]string{"secret": "synthetic-private-value"}
	if err := Save(path, original); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, []byte(original["secret"])) {
		t.Fatal("plaintext secret was persisted")
	}
	var result map[string]string
	if err := Load(path, &result); err != nil || result["secret"] != original["secret"] {
		t.Fatalf("roundtrip failed: %v", err)
	}
	raw[len(raw)/2] ^= 0xFF
	os.WriteFile(path, raw, 0600)
	if Load(path, &result) == nil {
		t.Fatal("tampered store was accepted")
	}
}

func TestWindowsStoreLockExcludesConcurrentWriters(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "missing", "state")
	lock, err := Lock(dir)
	if err != nil {
		t.Fatal(err)
	}
	if duplicate, err := Lock(dir); !errors.Is(err, ErrInUse) {
		duplicate.Close()
		lock.Close()
		t.Fatalf("second lock: %v", err)
	}
	lock.Close()
	next, err := Lock(dir)
	if err != nil {
		t.Fatal(err)
	}
	next.Close()
	if relative, err := Lock("state"); err == nil {
		relative.Close()
		t.Fatal("relative directory accepted")
	}
}
