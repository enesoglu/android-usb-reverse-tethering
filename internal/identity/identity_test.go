package identity

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/enesoglu/android-usb-reverse-tethering/internal/private"
)

func TestIdentityPersistsAndDoesNotResetAfterCorruption(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "private")
	first, err := LoadOrCreate(dir)
	if err != nil {
		t.Fatal(err)
	}
	again, err := LoadOrCreate(dir)
	if err != nil || first.Pin != again.Pin {
		t.Fatal("identity did not persist")
	}
	path := filepath.Join(dir, "identity"+private.Extension)
	os.WriteFile(path, []byte("corrupted"), 0600)
	if _, err := LoadOrCreate(dir); err == nil {
		t.Fatal("identity silently reset")
	}
}

func TestMissingIdentityDoesNotReplaceExistingPairingIdentity(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "settings"+private.Extension), []byte("existing protected settings"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadOrCreate(dir); err == nil {
		t.Fatal("missing identity silently regenerated alongside existing pairings")
	}
}
