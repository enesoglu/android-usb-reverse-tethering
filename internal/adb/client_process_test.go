//go:build windows || (linux && !android) || (darwin && !ios)

package adb

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const syntheticInstalledAPK = "/data/app/~~synthetic==/dev.usbreverse.lab-example==/base.apk"

func syntheticCompanion(t *testing.T) (apk, digest string) {
	t.Helper()
	apk = filepath.Join(t.TempDir(), "companion.apk")
	data := []byte("synthetic companion apk")
	if err := os.WriteFile(apk, data, 0600); err != nil {
		t.Fatalf("write APK fixture: %v", err)
	}
	return apk, fmt.Sprintf("%x", sha256.Sum256(data))
}

func TestRunADBOnlyExecutesAbsoluteADBNames(t *testing.T) {
	ctx := context.Background()
	if _, err := runADB(ctx, executableName, "", "version"); err == nil || err.Error() != adbNotFound {
		t.Fatalf("relative executable error = %v, want %q", err, adbNotFound)
	}
	impostor := filepath.Join(t.TempDir(), "not-"+executableName)
	if _, err := runADB(ctx, impostor, "", "version"); err == nil || err.Error() != adbNotFound {
		t.Fatalf("impostor executable error = %v, want %q", err, adbNotFound)
	}
	missing := filepath.Join(t.TempDir(), executableName)
	if _, err := runADB(ctx, missing, "", "version"); err == nil || err.Error() == adbNotFound {
		t.Fatalf("missing executable error = %v, want an ADB failure", err)
	}
}

func TestListKeepsOnlyReportedDeviceStates(t *testing.T) {
	fake := installFakeADB(t, map[string]fakeResult{
		fakeADBCommand("devices", "-l"): {Stdout: "List of devices attached\n" +
			"synthetic-one device usb:1-2 model:Synthetic_Phone transport_id:7\n" +
			"synthetic-two unauthorized transport_id:8\n" +
			"synthetic-three offline transport_id:9\n" +
			"synthetic-four recovery transport_id:10\n" +
			"synthetic-five no permissions (user in plugdev group) transport_id:11\n" +
			"\n"},
	})
	client := &Client{Path: NewExePath(fake.path)}
	devices, err := client.List(context.Background())
	if err != nil {
		t.Fatalf("list devices: %v", err)
	}
	if len(devices) != 3 {
		t.Fatalf("parsed %d devices, want 3: %#v", len(devices), devices)
	}
	if devices[0].Serial != "synthetic-one" || devices[0].Model != "Synthetic Phone" || devices[0].Transport != "7" || devices[0].State != "device" {
		t.Fatalf("first device = %#v", devices[0])
	}
	if devices[1].State != "unauthorized" || devices[2].State != "offline" {
		t.Fatalf("authorization state was dropped: %#v", devices)
	}
	calls := fake.calls(t)
	if len(calls) != 1 || !slices.Equal(calls[0].Args, []string{"devices", "-l"}) {
		t.Fatalf("unexpected ADB calls: %#v", calls)
	}
}

func TestListReportsADBFailure(t *testing.T) {
	fake := installFakeADB(t, map[string]fakeResult{})
	client := &Client{Path: NewExePath(fake.path)}
	if _, err := client.List(context.Background()); err == nil {
		t.Fatal("failed ADB listing was reported as success")
	}
}

func TestCheckUSBRequiresDirectUSBTransport(t *testing.T) {
	for _, test := range []struct {
		name    string
		device  Device
		script  map[string]fakeResult
		want    bool
		noCalls bool
	}{
		{
			name:   "USB transport",
			device: Device{Serial: "synthetic-phone", Transport: "7"},
			script: map[string]fakeResult{fakeADBCommand("-t", "7", "get-devpath"): {Stdout: "usb:1-2\n"}},
			want:   true,
		},
		{
			name:   "unknown path confirmed by the USB selector",
			device: Device{Serial: "synthetic-phone", Transport: "7"},
			script: map[string]fakeResult{
				fakeADBCommand("-t", "7", "get-devpath"): {Stdout: "unknown\n"},
				fakeADBCommand("-d", "get-serialno"):     {Stdout: "synthetic-phone\n"},
			},
			want: true,
		},
		{
			name:   "network device is a different serial",
			device: Device{Serial: "192.0.2.9:5555", Transport: "8"},
			script: map[string]fakeResult{
				fakeADBCommand("-t", "8", "get-devpath"): {Stdout: "unknown\n"},
				fakeADBCommand("-d", "get-serialno"):     {Stdout: "synthetic-phone\n"},
			},
		},
		{
			name:   "unresolvable path",
			device: Device{Serial: "synthetic-phone", Transport: "7"},
			script: map[string]fakeResult{fakeADBCommand("-t", "7", "get-devpath"): {Stdout: "unknown\n"}},
		},
		{
			name:   "network path is rejected outright",
			device: Device{Serial: "network-phone", Transport: "7"},
			script: map[string]fakeResult{fakeADBCommand("-t", "7", "get-devpath"): {Stdout: "192.0.2.9:5555\n"}},
		},
		{
			name:    "missing transport",
			device:  Device{Serial: "synthetic-phone"},
			noCalls: true,
		},
		{
			name:    "zero transport",
			device:  Device{Serial: "synthetic-phone", Transport: "0"},
			noCalls: true,
		},
		{
			name:    "non-numeric transport",
			device:  Device{Serial: "synthetic-phone", Transport: "seven"},
			noCalls: true,
		},
		{
			name:    "shell syntax in serial",
			device:  Device{Serial: "synthetic-phone;invalid", Transport: "7"},
			noCalls: true,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			fake := installFakeADB(t, test.script)
			client := &Client{Path: NewExePath(fake.path)}
			err := client.CheckUSB(context.Background(), test.device)
			if (err == nil) != test.want {
				t.Fatalf("CheckUSB error = %v, want success %v", err, test.want)
			}
			if calls := fake.calls(t); test.noCalls && len(calls) != 0 {
				t.Fatalf("rejected device still reached adb: %#v", calls)
			}
		})
	}
}

func TestPrepareProvisionsAndReleasesSyntheticDevice(t *testing.T) {
	apk, digest := syntheticCompanion(t)
	device := Device{Serial: "synthetic-phone", Transport: "7", State: "device"}
	config := Provision{
		MTU:      9000,
		AttachID: "synthetic-attach",
		Port:     31417,
		Pin:      "000000",
		Nonce:    "synthetic-session-nonce-not-a-secret",
		DNS:      "1.1.1.1",
	}
	fake := installFakeADB(t, map[string]fakeResult{
		fakeADBCommand("-t", "7", "get-devpath"):                                                                                       {Stdout: "usb:1-2\n"},
		fakeADBCommand("-t", "7", "shell", "dumpsys", "package", "dev.usbreverse.lab"):                                                 {Stdout: "Packages:\n  User 0: installed=true stopped=false\n"},
		fakeADBCommand("-t", "7", "shell", "pm", "path", "dev.usbreverse.lab"):                                                         {Stdout: "package:" + syntheticInstalledAPK + "\n"},
		fakeADBCommand("-t", "7", "shell", "sha256sum", syntheticInstalledAPK):                                                         {Stdout: digest + "  " + syntheticInstalledAPK + "\n"},
		fakeADBCommand("-t", "7", "reverse", "--no-rebind", "tcp:31417", "tcp:31417"):                                                  {},
		fakeADBCommand("-t", "7", "shell", "sh"):                                                                                       {Stdout: "Result: Bundle[{result=started}]\n"},
		fakeADBCommand("-t", "7", "shell", "am", "start", "-n", "dev.usbreverse.lab/dev.usbreverse.lab.MainActivity"):                  {Stdout: "Starting: Intent { }\n"},
		fakeADBCommand("-t", "7", "shell", "content", "call", "--uri", "content://dev.usbreverse.lab.diagnostics", "--method", "stop"): {},
		fakeADBCommand("-t", "7", "reverse", "--remove", "tcp:31417"):                                                                  {},
	})
	client := &Client{APK: apk, Path: NewExePath(fake.path)}
	cleanup, err := client.Prepare(context.Background(), device, config, true)
	if err != nil {
		t.Fatalf("prepare: %v", err)
	}
	if cleanup == nil {
		t.Fatal("prepare returned no cleanup lease")
	}
	cleanup()

	raw, err := json.Marshal(config)
	if err != nil {
		t.Fatalf("encode provision fixture: %v", err)
	}
	encoded := base64.StdEncoding.EncodeToString(raw)
	want := [][]string{
		{"-t", "7", "get-devpath"},
		{"-t", "7", "shell", "dumpsys", "package", "dev.usbreverse.lab"},
		{"-t", "7", "shell", "pm", "path", "dev.usbreverse.lab"},
		{"-t", "7", "shell", "sha256sum", syntheticInstalledAPK},
		{"-t", "7", "reverse", "--no-rebind", "tcp:31417", "tcp:31417"},
		{"-t", "7", "shell", "sh"},
		{"-t", "7", "shell", "am", "start", "-n", "dev.usbreverse.lab/dev.usbreverse.lab.MainActivity"},
		{"-t", "7", "shell", "content", "call", "--uri", "content://dev.usbreverse.lab.diagnostics", "--method", "stop"},
		{"-t", "7", "reverse", "--remove", "tcp:31417"},
	}
	calls := fake.calls(t)
	if len(calls) != len(want) {
		t.Fatalf("recorded %d ADB calls, want %d: %#v", len(calls), len(want), calls)
	}
	for index, call := range calls {
		command := strings.Join(call.Args, " ")
		if !slices.Equal(call.Args, want[index]) {
			t.Errorf("call %d = %q, want %q", index, call.Args, want[index])
		}
		// The session nonce and the encoded configuration must never appear in a
		// host process argument; they travel on stdin only.
		if strings.Contains(command, config.Nonce) || strings.Contains(command, encoded) {
			t.Errorf("call %d leaks the session configuration in argv: %q", index, command)
		}
	}
	if got, want := calls[5].Stdin, backgroundProvisionScript(client.providerURI(), encoded); got != want {
		t.Errorf("provision script on stdin = %q, want %q", got, want)
	}
}

func TestPrepareRefusesForceStoppedCompanion(t *testing.T) {
	fake := installFakeADB(t, map[string]fakeResult{
		fakeADBCommand("-t", "7", "get-devpath"):                                       {Stdout: "usb:1-2\n"},
		fakeADBCommand("-t", "7", "shell", "dumpsys", "package", "dev.usbreverse.lab"): {Stdout: "Packages:\n  User 0: installed=true stopped=true\n"},
	})
	client := &Client{APK: filepath.Join(t.TempDir(), "missing.apk"), Path: NewExePath(fake.path)}
	cleanup, err := client.Prepare(context.Background(), Device{Serial: "synthetic-phone", Transport: "7"}, Provision{Port: 31417}, true)
	if !errors.Is(err, ErrForceStopped) {
		t.Fatalf("prepare error = %v, want %v", err, ErrForceStopped)
	}
	if cleanup != nil {
		t.Fatal("force-stopped companion returned a cleanup lease")
	}
	if calls := fake.calls(t); len(calls) != 2 {
		t.Fatalf("force-stopped companion received %d ADB calls, want 2: %#v", len(calls), calls)
	}
}

func TestPrepareInstallsChangedCompanion(t *testing.T) {
	apk, _ := syntheticCompanion(t)
	fake := installFakeADB(t, map[string]fakeResult{
		fakeADBCommand("-t", "7", "get-devpath"):                                                                                       {Stdout: "usb:1-2\n"},
		fakeADBCommand("-t", "7", "shell", "pm", "path", "dev.usbreverse.lab"):                                                         {Code: 1},
		fakeADBCommand("-t", "7", "install", "-r", apk):                                                                                {Stdout: "Success\n"},
		fakeADBCommand("-t", "7", "reverse", "--no-rebind", "tcp:31417", "tcp:31417"):                                                  {},
		fakeADBCommand("-t", "7", "shell", "sh"):                                                                                       {Stdout: "Result: Bundle[{result=suppressed}]\n"},
		fakeADBCommand("-t", "7", "shell", "content", "call", "--uri", "content://dev.usbreverse.lab.diagnostics", "--method", "stop"): {},
		fakeADBCommand("-t", "7", "reverse", "--remove", "tcp:31417"):                                                                  {},
	})
	client := &Client{APK: apk, Path: NewExePath(fake.path)}
	cleanup, err := client.Prepare(context.Background(), Device{Serial: "synthetic-phone", Transport: "7"}, Provision{Port: 31417, Background: true}, false)
	if err != nil {
		t.Fatalf("prepare: %v", err)
	}
	if cleanup == nil {
		t.Fatal("prepare returned no cleanup lease")
	}
	cleanup()
	calls := fake.calls(t)
	if len(calls) != 7 {
		t.Fatalf("recorded %d ADB calls, want 7: %#v", len(calls), calls)
	}
	if !slices.Equal(calls[2].Args, []string{"-t", "7", "install", "-r", apk}) {
		t.Fatalf("install call = %q", calls[2].Args)
	}
	for _, call := range calls {
		if len(call.Args) >= 5 && slices.Equal(call.Args[2:5], []string{"shell", "am", "start"}) {
			t.Fatal("background provisioning launched the activity")
		}
	}
}

func TestPrepareReportsInstallFailure(t *testing.T) {
	apk, _ := syntheticCompanion(t)
	fake := installFakeADB(t, map[string]fakeResult{
		fakeADBCommand("-t", "7", "get-devpath"):                               {Stdout: "usb:1-2\n"},
		fakeADBCommand("-t", "7", "shell", "pm", "path", "dev.usbreverse.lab"): {Code: 1},
		fakeADBCommand("-t", "7", "install", "-r", apk):                        {Stdout: "Failure [INSTALL_FAILED_UPDATE_INCOMPATIBLE]\n"},
	})
	client := &Client{APK: apk, Path: NewExePath(fake.path)}
	cleanup, err := client.Prepare(context.Background(), Device{Serial: "synthetic-phone", Transport: "7"}, Provision{Port: 31417}, false)
	if err == nil || !strings.Contains(err.Error(), "could not verify/install") {
		t.Fatalf("prepare error = %v, want an install failure", err)
	}
	if cleanup != nil {
		t.Fatal("failed install returned a cleanup lease")
	}
	for _, call := range fake.calls(t) {
		if len(call.Args) > 2 && call.Args[2] == "reverse" {
			t.Fatalf("failed install still claimed a mapping: %#v", call.Args)
		}
	}
}

func TestFindUsesConfiguredPlatformTools(t *testing.T) {
	root := t.TempDir()
	t.Setenv("LOCALAPPDATA", filepath.Join(root, "local"))
	t.Setenv("ANDROID_HOME", filepath.Join(root, "home"))
	t.Setenv("ANDROID_SDK_ROOT", filepath.Join(root, "root"))
	t.Setenv("PATH", "")
	var absolute []string
	for _, candidate := range candidates() {
		if filepath.IsAbs(candidate) {
			absolute = append(absolute, candidate)
		}
	}
	if len(absolute) == 0 {
		t.Skip("no absolute ADB candidate on this platform")
	}
	target := absolute[len(absolute)-1]
	if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("synthetic adb discovery fixture"), 0700); err != nil {
		t.Fatal(err)
	}
	if got := Find(); got != target {
		t.Fatalf("Find() = %q, want %q", got, target)
	}
	// A directory that merely carries the executable name is not usable ADB.
	decoy := absolute[0]
	if decoy != target && !strings.HasPrefix(target, filepath.Dir(decoy)+string(filepath.Separator)) {
		if err := os.MkdirAll(decoy, 0700); err == nil {
			if got := Find(); got != target {
				t.Fatalf("directory decoy: Find() = %q, want %q", got, target)
			}
		}
	}
}
