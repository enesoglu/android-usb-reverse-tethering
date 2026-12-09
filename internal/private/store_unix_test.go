//go:build (linux && !android) || (darwin && !ios)

package private

import (
	"os"
	"path/filepath"
	"testing"
)

func TestUnixStoreRejectsSharedFilesAndSymlinks(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	path := filepath.Join(dir, "settings"+Extension)
	if err := Save(path, "synthetic"); err != nil {
		t.Fatal(err)
	}
	var result string
	if err := Load(path, &result); err != nil || result != "synthetic" {
		t.Fatalf("roundtrip failed: %v", err)
	}
	if err := os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}
	if err := Load(path, &result); err == nil {
		t.Fatal("shared file accepted")
	}
	link := filepath.Join(dir, "other"+Extension)
	if err := os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	if err := Load(link, &result); err == nil {
		t.Fatal("symlink accepted")
	}
	if err := os.Chmod(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := Load(path, &result); err == nil {
		t.Fatal("shared directory accepted")
	}
}

func TestUnixStoreLockExcludesConcurrentWriters(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	lock, err := Lock(dir)
	if err != nil {
		t.Fatal(err)
	}
	if duplicate, err := Lock(dir); err == nil {
		duplicate.Close()
		lock.Close()
		t.Fatal("second lock acquired")
	}
	lock.Close()
	next, err := Lock(dir)
	if err != nil {
		t.Fatal(err)
	}
	next.Close()
}
