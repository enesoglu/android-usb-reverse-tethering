//go:build (linux && !android) || (darwin && !ios)

package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/enesoglu/android-usb-reverse-tethering/internal/adb"
	"github.com/enesoglu/android-usb-reverse-tethering/internal/private"
)

func TestHelpGroupsFlagsByAction(t *testing.T) {
	var diagnostic bytes.Buffer
	if err := run(context.Background(), []string{"-h"}, io.Discard, &diagnostic); err != nil {
		t.Fatal(err)
	}
	help := diagnostic.String()
	groups := []struct {
		heading string
		flags   []string
	}{
		{"Devices and connect:", []string{"-adb"}},
		{"Connect and forget:", []string{"-data", "-dev"}},
		{"Connect only:", []string{"-apk", "-sha256", "-remember", "-ipv6"}},
	}
	for i, group := range groups {
		_, rest, found := strings.Cut(help, group.heading)
		if !found {
			t.Fatalf("missing heading %q in help:\n%s", group.heading, help)
		}
		if i+1 < len(groups) {
			rest, _, found = strings.Cut(rest, groups[i+1].heading)
			if !found {
				t.Fatalf("missing or misordered group %q", groups[i+1].heading)
			}
		}
		for _, other := range groups {
			for _, name := range other.flags {
				want := other.heading == group.heading
				if got := strings.Contains(rest, "  "+name); got != want {
					t.Errorf("group %q contains %s: %v, want %v", group.heading, name, got, want)
				}
			}
		}
	}
	if !strings.Contains(help, "default development state directory") {
		t.Error("help does not explain development state directory")
	}
}

func TestRunUsageErrors(t *testing.T) {
	tests := []struct {
		name      string
		args      []string
		wantError string
		wantUsage bool
	}{
		{"unknown action", []string{"unknown", "synthetic-serial"}, "choose devices, connect SERIAL, or forget SERIAL", true},
		{"missing serial", []string{"connect"}, "choose devices, connect SERIAL, or forget SERIAL", true},
		{"missing apk", []string{"-sha256", strings.Repeat("a", 64), "connect", "synthetic-serial"}, "connect requires -apk and -sha256 for the signed companion", false},
		{"missing sha256", []string{"-apk", "synthetic.apk", "connect", "synthetic-serial"}, "connect requires -apk and -sha256 for the signed companion", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var diagnostic bytes.Buffer
			err := run(t.Context(), tc.args, io.Discard, &diagnostic)
			if err == nil || err.Error() != tc.wantError {
				t.Fatalf("run() error = %v, want %q", err, tc.wantError)
			}
			if tc.wantUsage && !strings.Contains(diagnostic.String(), "Usage: usb-relay-cli [options] devices | connect SERIAL | forget SERIAL") {
				t.Errorf("missing usage in diagnostic output: %q", diagnostic.String())
			}
		})
	}
}

func TestCompanionChecksum(t *testing.T) {
	dir := t.TempDir()
	apk := filepath.Join(dir, "original.apk")
	data := []byte("synthetic companion")
	if err := os.WriteFile(apk, data, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := stageCompanion(dir, apk, strings.Repeat("0", 64)); err == nil {
		t.Fatal("wrong checksum was accepted")
	}
	files, err := filepath.Glob(filepath.Join(dir, "companion-*.apk"))
	if err != nil || len(files) != 0 {
		t.Fatalf("unexpected staged files after failure: %v, %v", files, err)
	}
	staged, err := stageCompanion(dir, apk, fmt.Sprintf("%x", sha256.Sum256(data)))
	if err != nil {
		t.Fatal(err)
	}
	copy, err := os.ReadFile(staged)
	if err != nil || !bytes.Equal(copy, data) {
		t.Fatalf("staged data differs: %v", err)
	}
}

type cancelOnApproval struct{ cancel context.CancelFunc }

func (out cancelOnApproval) Write(data []byte) (int, error) {
	if strings.Contains(string(data), "Approve the VPN") {
		out.cancel()
	}
	return len(data), nil
}

func TestForegroundConnectionReleasesADBMapping(t *testing.T) {
	dir := t.TempDir()
	log := filepath.Join(dir, "adb.log")
	t.Setenv("USB_RELAY_TEST_ADB_LOG", log)
	adb := filepath.Join(dir, "adb")
	script := `#!/bin/sh
case "$*" in
  "devices -l") printf 'List of devices attached\nsynthetic-phone device usb:1-2 model:Synthetic_Phone transport_id:7\n' ;;
  "-t 7 get-devpath") printf 'usb:1-2\n' ;;
  "-t 7 shell pm path "*) exit 1 ;;
  "-t 7 install -r "*) printf 'Success\n' ;;
  "-t 7 reverse --no-rebind "*) printf 'claim\n' >> "$USB_RELAY_TEST_ADB_LOG" ;;
  "-t 7 shell sh") cat >/dev/null ;;
  "-t 7 shell content call --uri content://io.github.enesoglu.usbrelay.diagnostics --method stop") printf 'stop\n' >> "$USB_RELAY_TEST_ADB_LOG" ;;
  "-t 7 reverse --remove "*) printf 'remove\n' >> "$USB_RELAY_TEST_ADB_LOG" ;;
  *) exit 1 ;;
esac
`
	if err := os.WriteFile(adb, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	var devices bytes.Buffer
	if err := run(context.Background(), []string{"-adb", adb, "devices"}, &devices, io.Discard); err != nil {
		t.Fatal(err)
	}
	if got := devices.String(); got != "\"synthetic-phone\"\tdevice\t\"Synthetic Phone\"\n" {
		t.Fatalf("unexpected device listing: %q", got)
	}

	apk := filepath.Join(dir, "fixture.apk")
	data := []byte("synthetic companion")
	if err := os.WriteFile(apk, data, 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	state := filepath.Join(dir, "state")
	args := []string{"-adb", adb, "-data", state, "-apk", apk, "-sha256", fmt.Sprintf("%x", sha256.Sum256(data)), "-remember", "connect", "synthetic-phone"}
	if err := run(ctx, args, cancelOnApproval{cancel}, io.Discard); err != nil {
		t.Fatal(err)
	}
	events, err := os.ReadFile(log)
	if err != nil || string(events) != "claim\nstop\nremove\n" {
		t.Fatalf("unexpected ADB lifecycle: %q, %v", events, err)
	}
	if _, err := os.Stat(filepath.Join(state, "settings"+private.Extension)); !os.IsNotExist(err) {
		t.Fatalf("a pairing was written before phone authentication: %v", err)
	}
}

func TestSelectedADBList(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "adb")
	script := `#!/bin/sh
[ "$*" = "devices -l" ] || exit 1
printf '%s' 'List of devices attached
synthetic-duplicate device usb:1-1 transport_id:7
synthetic-single device usb:1-2 transport_id:8
synthetic-duplicate device usb:1-3 transport_id:9
'
`
	if err := os.WriteFile(path, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}

	t.Run("duplicate transports", func(t *testing.T) {
		client := selectedADB{Client: adb.Client{Path: adb.NewExePath(path)}, serial: "synthetic-duplicate"}
		devices, err := client.List(t.Context())
		if err == nil || !strings.Contains(err.Error(), "more than one ADB transport has that serial") {
			t.Fatalf("expected duplicate transport error, got %v", err)
		}
		if len(devices) != 0 {
			t.Fatalf("ambiguous serial returned devices: %+v", devices)
		}
	})

	t.Run("single match", func(t *testing.T) {
		client := selectedADB{Client: adb.Client{Path: adb.NewExePath(path)}, serial: "synthetic-single"}
		devices, err := client.List(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if len(devices) != 1 || devices[0].Serial != client.serial || devices[0].Transport != "8" {
			t.Fatalf("expected only the selected device on transport 8, got %+v", devices)
		}
	})
}
