//go:build (linux && !android) || (darwin && !ios)

package private

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"syscall"

	"golang.org/x/sys/unix"
)

const Extension = ".private.json"
const maxRecord = 1024 * 1024

func checkOwner(info os.FileInfo) error {
	if info.Mode().Perm()&0077 != 0 || info.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) {
		return errors.New("private store must be owned by the current user and inaccessible to others")
	}
	return nil
}

func checkDirectory(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return errors.New("private store path must be a directory")
	}
	return checkOwner(info)
}

func makeDirectory(path string) error {
	if err := os.MkdirAll(path, 0700); err != nil {
		return err
	}
	return checkDirectory(path)
}

func openRecord(path string, flags int) (*os.File, error) {
	fd, err := unix.Open(path, flags|unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0600)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	file := os.NewFile(uintptr(fd), path)
	info, err := file.Stat()
	if err == nil && !info.Mode().IsRegular() {
		err = errors.New("private record must be a regular file")
	}
	if err == nil {
		err = checkOwner(info)
	}
	if err != nil {
		file.Close()
		return nil, err
	}
	return file, nil
}

// Lock reserves a data directory until the returned file is closed.
func Lock(dir string) (*os.File, error) {
	if !filepath.IsAbs(dir) {
		return nil, errors.New("private data directory must be an absolute path")
	}
	if err := makeDirectory(dir); err != nil {
		return nil, err
	}
	file, err := openRecord(filepath.Join(dir, "session.lock"), unix.O_RDWR|unix.O_CREAT)
	if err != nil {
		return nil, err
	}
	if err := unix.Flock(int(file.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		file.Close()
		if errors.Is(err, unix.EWOULDBLOCK) {
			return nil, errors.New("USB Relay is already using this data directory")
		}
		return nil, err
	}
	return file, nil
}

// Save atomically replaces a bounded JSON record with an owner-only file.
func Save(path string, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	if len(data) > maxRecord {
		return errors.New("private record exceeds size limit")
	}
	dir := filepath.Dir(path)
	if err := makeDirectory(dir); err != nil {
		return err
	}
	file, err := os.CreateTemp(dir, ".pending-")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	if _, err := file.Write(data); err != nil {
		file.Close()
		return err
	}
	if err := file.Sync(); err != nil {
		file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}

// Load refuses symlinks, shared files and malformed or oversized records.
func Load(path string, value any) error {
	if err := checkDirectory(filepath.Dir(path)); err != nil {
		return err
	}
	file, err := openRecord(path, unix.O_RDONLY)
	if err != nil {
		return err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxRecord+1))
	if err != nil {
		return err
	}
	if len(data) > maxRecord {
		return errors.New("private record exceeds size limit")
	}
	return json.Unmarshal(data, value)
}
