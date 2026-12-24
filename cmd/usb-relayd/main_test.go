//go:build windows

package main

import (
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/enesoglu/android-usb-reverse-tethering/internal/private"
)

const daemonEnv = "USB_RELAYD_TEST_DAEMON"

// The test binary runs as the daemon when the tests start it with daemonEnv.
func TestMain(m *testing.M) {
	if os.Getenv(daemonEnv) != "" {
		main()
		return
	}
	os.Exit(m.Run())
}

type event struct {
	Type    string `json:"type"`
	Message string `json:"message"`
}

type daemon struct {
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	output *json.Decoder
}

// startDaemon uses a missing adb.exe so that no real phone is contacted.
func startDaemon(t *testing.T, data string) *daemon {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-data", data, "-adb", filepath.Join(t.TempDir(), "missing", "adb.exe"))
	cmd.Env = append(os.Environ(), daemonEnv+"=1", "LOCALAPPDATA="+t.TempDir())
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	watchdog := time.AfterFunc(30*time.Second, func() { cmd.Process.Kill() })
	t.Cleanup(func() {
		stdin.Close()
		cmd.Wait()
		watchdog.Stop()
	})
	return &daemon{cmd: cmd, stdin: stdin, output: json.NewDecoder(stdout)}
}

func (d *daemon) next(t *testing.T) event {
	t.Helper()
	var value event
	if err := d.output.Decode(&value); err != nil {
		t.Fatalf("daemon output: %v", err)
	}
	return value
}

func TestSecondDaemonIsRefused(t *testing.T) {
	t.Parallel()
	data := filepath.Join(t.TempDir(), "state")
	first := startDaemon(t, data)
	if got := first.next(t); got.Type != "snapshot" {
		t.Fatalf("first daemon: %+v", got)
	}
	second := startDaemon(t, data)
	if got := second.next(t); got.Type != "fatal" || got.Message != private.ErrInUse.Error() {
		t.Fatalf("second daemon: %+v", got)
	}
	// It must exit by itself while its control pipe is still open.
	var extra event
	if err := second.output.Decode(&extra); err != io.EOF {
		t.Fatalf("second daemon kept running: %+v %v", extra, err)
	}
	if got := first.next(t); got.Type != "snapshot" {
		t.Fatalf("first daemon stopped: %+v", got)
	}
}

func TestDaemonWaitsForClosingDaemon(t *testing.T) {
	t.Parallel()
	data := filepath.Join(t.TempDir(), "state")
	lock, err := private.Lock(data)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	next := startDaemon(t, data)
	time.Sleep(time.Second)
	if _, err := os.Stat(filepath.Join(data, "identity"+private.Extension)); !os.IsNotExist(err) {
		t.Fatalf("identity was loaded before the lock: %v", err)
	}
	lock.Close()
	if got := next.next(t); got.Type != "snapshot" {
		t.Fatalf("waiting daemon: %+v", got)
	}
}

func TestKilledDaemonReleasesLock(t *testing.T) {
	t.Parallel()
	data := filepath.Join(t.TempDir(), "state")
	first := startDaemon(t, data)
	first.next(t)
	if err := first.cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	if got := startDaemon(t, data).next(t); got.Type != "snapshot" {
		t.Fatalf("restarted daemon: %+v", got)
	}
}
