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
	"github.com/enesoglu/android-usb-reverse-tethering/internal/manager"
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
		{"General:", []string{"-version"}},
		{"Devices and connect:", []string{"-adb"}},
		{"Paired, connect, and forget:", []string{"-data", "-dev"}},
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

func TestVersion(t *testing.T) {
	var output, diagnostic bytes.Buffer
	if err := run(context.Background(), []string{"-version"}, &output, &diagnostic); err != nil {
		t.Fatal(err)
	}
	if got, want := output.String(), "usb-relay-cli development\n"; got != want || diagnostic.Len() != 0 {
		t.Fatalf("stdout = %q, want %q, stderr = %q", got, want, diagnostic.String())
	}
}

func TestRunUsageErrors(t *testing.T) {
	t.Chdir(t.TempDir())
	tests := []struct {
		name      string
		args      []string
		wantError string
		wantUsage bool
	}{
		{"unknown action", []string{"unknown", "synthetic-serial"}, "choose devices, paired, connect SERIAL, or forget SERIAL", true},
		{"paired takes no serial", []string{"paired", "synthetic-serial"}, "choose devices, paired, connect SERIAL, or forget SERIAL", true},
		{"paired rejects relative state", []string{"-data", "st", "paired"}, "private data directory must be an absolute path", false},
		{"forget rejects relative state", []string{"-data", "st", "forget", "synthetic-serial"}, "private data directory must be an absolute path", false},
		{"missing serial", []string{"connect"}, "choose devices, paired, connect SERIAL, or forget SERIAL", true},
		{"development requires an explicit companion", []string{"-dev", "connect", "synthetic-serial"}, "connect requires -apk and -sha256 for the signed companion", false},
		{"empty override", []string{"-apk", "", "connect", "synthetic-serial"}, "connect requires -apk and -sha256 for the signed companion", false},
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
			if tc.wantUsage && !strings.Contains(diagnostic.String(), "Usage: usb-relay-cli [options] devices | paired | connect SERIAL | forget SERIAL") {
				t.Errorf("missing usage in diagnostic output: %q", diagnostic.String())
			}
		})
	}
}

func TestPairedWithoutState(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "missing-state")
	var output bytes.Buffer
	if err := run(t.Context(), []string{"-data", dir, "-adb", filepath.Join(dir, "missing-adb"), "paired"}, &output, io.Discard); err != nil {
		t.Fatal(err)
	}
	if got := output.String(); got != "No saved pairings.\n" {
		t.Fatalf("paired output = %q", got)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("paired created a state directory: %v", err)
	}
}

func TestPairedListsMetadataWithoutChangingSettings(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	path := filepath.Join(dir, "settings"+private.Extension)
	when := time.Date(2026, 7, 2, 15, 45, 0, 0, time.FixedZone("offset", 2*60*60))
	cfg := manager.DefaultConfig()
	cfg.Trusted = []manager.Trusted{
		{Serial: "synthetic-one", Model: "Sample Tablet", Pin: "unprinted-marker-one", PairedAt: when},
		{Serial: "synthetic-two", Model: "Sample\tPhone", Pin: "unprinted-marker-two", PairedAt: when.Add(time.Hour)},
	}
	if err := private.Save(path, cfg); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	// A connection can own the writer lock while a user consults the list.
	lock, err := private.Lock(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	var output bytes.Buffer
	if err := run(t.Context(), []string{"-data", dir, "-adb", filepath.Join(dir, "missing-adb"), "paired"}, &output, io.Discard); err != nil {
		t.Fatal(err)
	}
	want := "\"synthetic-one\"\t\"Sample Tablet\"\t2026-07-02T13:45:00Z\n" +
		"\"synthetic-two\"\t\"Sample\\tPhone\"\t2026-07-02T14:45:00Z\n"
	if got := output.String(); got != want {
		t.Fatalf("paired output = %q, want %q", got, want)
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("paired changed saved settings: %v", err)
	}
}

func TestPairedDevelopmentState(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", home)
	base, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	cfg := manager.DefaultConfig()
	cfg.Trusted = []manager.Trusted{{Serial: "synthetic-dev", Model: "Example", Pin: "unprinted-marker"}}
	if err := private.Save(filepath.Join(base, "usb-relay-dev", "settings"+private.Extension), cfg); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"paired"}, "No saved pairings.\n"},
		{[]string{"-dev", "paired"}, "\"synthetic-dev\"\t\"Example\"\tunknown\n"},
	} {
		var output bytes.Buffer
		if err := run(t.Context(), tc.args, &output, io.Discard); err != nil || output.String() != tc.want {
			t.Fatalf("run(%v) = %q, %v; want %q", tc.args, output.String(), err, tc.want)
		}
	}
}

func TestBundledCompanion(t *testing.T) {
	payload := []byte("synthetic companion")
	const apkName = "usb-transfer-lab.apk"
	sha := fmt.Sprintf("%x", sha256.Sum256(payload))
	wrong := strings.Repeat("0", 64)
	for _, tc := range []struct {
		name, sums string
		noAPK      bool
		wantError  string
	}{
		{"text mode", wrong + "  usb-relay-cli\n" + sha + "  " + apkName + "\n", false, ""},
		{"binary mode", sha + " *" + apkName + "\r\n", false, ""},
		{"missing APK", sha + "  " + apkName, true, apkName},
		{"missing manifest", "", false, "SHA256SUMS.txt"},
		{"no exact entry", sha + "  other/" + apkName, false, "no " + apkName + " entry"},
		{"duplicate entry", sha + "  " + apkName + "\n" + wrong + "  " + apkName, false, "multiple " + apkName + " entries"},
		{"wrong hash", wrong + "  " + apkName, false, "failed size or SHA-256 verification"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if !tc.noAPK {
				if err := os.WriteFile(filepath.Join(dir, apkName), payload, 0600); err != nil {
					t.Fatal(err)
				}
			}
			if tc.sums != "" {
				if err := os.WriteFile(filepath.Join(dir, "SHA256SUMS.txt"), []byte(tc.sums), 0600); err != nil {
					t.Fatal(err)
				}
			}
			path, checksum, err := bundledCompanion(dir)
			if err == nil {
				_, err = stageCompanion(t.TempDir(), path, checksum)
			}
			if tc.wantError == "" {
				if err != nil || checksum != sha || path != filepath.Join(dir, apkName) {
					t.Fatalf("bundled companion = %q, %q, %v", path, checksum, err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.wantError) {
				t.Fatalf("error = %v, want %q", err, tc.wantError)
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

func TestCompanionStagingRejections(t *testing.T) {
	for _, tc := range []struct {
		name      string
		size      int64
		directory bool
		checksum  string
		wantError string
	}{
		{"short checksum", 1, false, strings.Repeat("0", 62), "expected a 64-character APK SHA-256"},
		{"non-hex checksum", 1, false, strings.Repeat("x", 64), "expected a 64-character APK SHA-256"},
		{"empty APK", 0, false, "", "companion APK failed size or SHA-256 verification"},
		{"directory", 0, true, strings.Repeat("0", 64), "the companion APK must be a regular file"},
		{"oversized APK", 64*1024*1024 + 1, false, "", "companion APK failed size or SHA-256 verification"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			source := filepath.Join(dir, "original.apk")
			checksum := tc.checksum
			if tc.directory {
				if err := os.Mkdir(source, 0700); err != nil {
					t.Fatal(err)
				}
			} else {
				apk, err := os.Create(source)
				if err != nil {
					t.Fatal(err)
				}
				defer apk.Close()
				// Truncate extends the fixture with sparse zero bytes, including
				// the byte beyond the allowed limit in the oversized case.
				if err := apk.Truncate(tc.size); err != nil {
					t.Fatal(err)
				}
				if checksum == "" {
					// Supply the correct hash even for invalid sizes so a hash
					// mismatch cannot make the empty/oversized cases pass.
					hash := sha256.New()
					if _, err := io.Copy(hash, apk); err != nil {
						t.Fatal(err)
					}
					checksum = fmt.Sprintf("%x", hash.Sum(nil))
				}
				if err := apk.Close(); err != nil {
					t.Fatal(err)
				}
			}
			staged, err := stageCompanion(dir, source, checksum)
			if err == nil || err.Error() != tc.wantError || staged != "" {
				t.Fatalf("stageCompanion = %q, %v; want no staged path and %q", staged, err, tc.wantError)
			}
			files, err := filepath.Glob(filepath.Join(dir, "companion-*.apk"))
			if err != nil || len(files) != 0 {
				t.Fatalf("unexpected staged files after rejection: %v, %v", files, err)
			}
		})
	}
}

type cancelOnApproval struct{ cancel context.CancelFunc }

func (out cancelOnApproval) Write(data []byte) (int, error) {
	if strings.Contains(string(data), "Approve the VPN") {
		out.cancel()
	}
	return len(data), nil
}

func TestDevicesUSBPermissions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "adb")
	script := `#!/bin/sh
[ "$*" = "devices -l" ] || exit 1
printf 'List of devices attached\n%s' "$USB_RELAY_TEST_ADB_OUTPUT"
`
	if err := os.WriteFile(path, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name, rows, want string
		hint             bool
	}{
		{"denied and ready", "synthetic-one no permissions; see USB setup\nsynthetic-two device model:Ready_Phone transport_id:4\nsynthetic-three no permissions (user in plugdev group)\n", "\"synthetic-one\"\tno permissions\t\"Android phone\"\n\"synthetic-two\"\tdevice\t\"Ready Phone\"\n\"synthetic-three\"\tno permissions\t\"Android phone\"\n", true},
		{"unknown only", "synthetic recovery transport_id:1\n", "No ADB devices found. Connect the phone by USB and approve USB debugging.\n", false},
		{"none", "", "No ADB devices found. Connect the phone by USB and approve USB debugging.\n", false},
		{"unauthorized", "synthetic unauthorized\n", "\"synthetic\"\tunauthorized\t\"Android phone\"\n", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("USB_RELAY_TEST_ADB_OUTPUT", tt.rows)
			var out, diag bytes.Buffer
			if err := run(t.Context(), []string{"-adb", path, "devices"}, &out, &diag); err != nil {
				t.Fatal(err)
			}
			if out.String() != tt.want {
				t.Fatalf("devices output = %q, want %q", out.String(), tt.want)
			}
			if n := strings.Count(diag.String(), "USB permissions"); (tt.hint && n != 1) || (!tt.hint && diag.Len() != 0) {
				t.Fatalf("unexpected permissions diagnostic %q", diag.String())
			}
		})
	}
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
