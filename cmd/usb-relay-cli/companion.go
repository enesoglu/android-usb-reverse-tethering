//go:build (linux && !android) || (darwin && !ios)

package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
)

const maxAPKSize = 64 * 1024 * 1024

// Stage the checked bytes in the private directory so ADB uses the verified copy.
func stageCompanion(dir, source, checksum string) (string, error) {
	expected, err := hex.DecodeString(checksum)
	if err != nil || len(expected) != sha256.Size {
		return "", errors.New("expected a 64-character APK SHA-256")
	}
	info, err := os.Stat(source)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", errors.New("the companion APK must be a regular file")
	}
	apk, err := os.Open(source)
	if err != nil {
		return "", err
	}
	defer apk.Close()
	file, err := os.CreateTemp(dir, "companion-*.apk")
	if err != nil {
		return "", err
	}
	name := file.Name()
	hash := sha256.New()
	size, copyErr := io.Copy(io.MultiWriter(file, hash), io.LimitReader(apk, maxAPKSize+1))
	closeErr := file.Close()
	if err := errors.Join(copyErr, closeErr); err != nil {
		os.Remove(name)
		return "", err
	}
	if size == 0 || size > maxAPKSize || !bytes.Equal(expected, hash.Sum(nil)) {
		os.Remove(name)
		return "", errors.New("companion APK failed size or SHA-256 verification")
	}
	return name, nil
}
