//go:build windows || (linux && !android) || (darwin && !ios)

package adb

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestDeviceParsingRetainsAuthorizationAndTransport(t *testing.T) {
	devices := ParseDevices("List of devices attached\nsynthetic-one device model:Synthetic_Phone transport_id:7\nsynthetic-two unauthorized transport_id:8\n")
	if len(devices) != 2 || devices[0].Model != "Synthetic Phone" || devices[0].Transport != "7" || devices[1].State != "unauthorized" {
		t.Fatalf("unexpected parse: %#v", devices)
	}
}

func TestUnknownPathRequiresUSBOnlySerialMatch(t *testing.T) {
	for _, test := range []struct {
		name, path, selected, usb string
		err                       error
		want                      bool
	}{
		{"USB serial match", "unknown", "synthetic-phone", "synthetic-phone\n", nil, true},
		{"different network device", "unknown", "192.0.2.5:5555", "synthetic-phone", nil, false},
		{"ambiguous USB", "unknown", "synthetic-phone", "", errors.New("multiple USB devices"), false},
		{"missing serial", "unknown", "", "", nil, false},
		{"reported USB", "usb:1-2", "synthetic-phone", "", nil, true},
		{"network path", "192.0.2.5:5555", "network-phone", "network-phone", nil, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			got := usbSelection(test.path, test.selected, func() (string, error) { return test.usb, test.err })
			if got != test.want {
				t.Fatalf("USB transport accepted=%v, want %v", got, test.want)
			}
		})
	}
}

func TestInstalledAPKPathRejectsAmbiguityAndShellSyntax(t *testing.T) {
	for _, test := range []struct {
		input string
		want  bool
	}{
		{"package:/data/app/~~synthetic==/dev.usbreverse.lab-example==/base.apk\n", true},
		{"package:/data/app/example/base.apk;id", false},
		{"package:/data/app/example/$(id)/base.apk", false},
		{"package:/data/app/../example/base.apk", false},
		{"package:/data/app/a/base.apk\npackage:/data/app/b/base.apk", false},
		{"package:/sdcard/hostile/base.apk", false},
	} {
		if got := installedAPKPath(test.input); (got != "") != test.want {
			t.Errorf("path accepted=%v, want %v", got != "", test.want)
		}
	}
}

func TestFindRejectsRelativeSDKAndCurrentDirectoryExecutable(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("LOCALAPPDATA", "")
	t.Setenv("ANDROID_HOME", "Android/Sdk")
	t.Setenv("ANDROID_SDK_ROOT", "Android/Sdk")
	t.Setenv("PATH", "")
	t.Setenv("GODEBUG", "execerrdot=1")
	if err := os.MkdirAll(filepath.Join("Android", "Sdk", "platform-tools"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{executableName, filepath.Join("Android", "Sdk", "platform-tools", executableName)} {
		if err := os.WriteFile(path, []byte("synthetic executable discovery fixture"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if got := Find(); got != "" {
		t.Fatalf("relative executable discovery must fail closed, got %q", got)
	}
}

func TestPublicCompanionUsesSeparateAppIDAndExistingClassNamespace(t *testing.T) {
	client := &Client{AppPackage: PublicPackage}
	if got := client.provisionComponent(); got != "io.github.enesoglu.usbrelay/dev.usbreverse.lab.ProvisionActivity" {
		t.Fatalf("wrong public component: %s", got)
	}
	if got := client.providerURI(); got != "content://io.github.enesoglu.usbrelay.diagnostics" {
		t.Fatalf("wrong public provider: %s", got)
	}
	development := &Client{}
	if development.packageName() != Package {
		t.Fatal("development identity changed")
	}
}

func TestExePathChangesADBAtRuntime(t *testing.T) {
	var zero Client
	if got := zero.adbPath(); got != Find() {
		t.Fatalf("nil path = %q, want Find() = %q", got, Find())
	}
	configured := filepath.Join(t.TempDir(), executableName)
	c := &Client{Path: NewExePath("")}
	copied := *c
	c.Path.Set(configured)
	if got := copied.adbPath(); got != configured {
		t.Fatalf("copy of the client sees %q, want %q", got, configured)
	}
	c.Path.Set("")
	if got := c.adbPath(); got != Find() {
		t.Fatalf("cleared path = %q, want Find() = %q", got, Find())
	}
	c.Path.Set(executableName)
	if _, err := c.run(context.Background(), "", "version"); err == nil || err.Error() != adbNotFound {
		t.Fatalf("relative path error = %v", err)
	}
}

func TestADBOutputIsBounded(t *testing.T) {
	var output adbOutput
	if n, err := output.Write(make([]byte, maxADBOutput)); n != maxADBOutput || err != nil {
		t.Fatalf("output at the limit: wrote %d, error %v", n, err)
	}
	if n, err := output.Write([]byte("extra")); n != 0 || err != errADBOutputLimit {
		t.Fatalf("output over the limit: wrote %d, error %v", n, err)
	}
	if !output.exceeded || output.buffer.Len() != maxADBOutput {
		t.Fatal("overflow was not detected before buffering")
	}
}

func TestProvisionScriptDoesNotWaitForTrampolineLaunch(t *testing.T) {
	got := provisionScript("dev.usbreverse.lab/.ProvisionActivity", "e30=")
	want := "am start -f 0x18000000 -n dev.usbreverse.lab/.ProvisionActivity --es config 'e30='\n"
	if got != want {
		t.Fatalf("provision script\n got %q\nwant %q", got, want)
	}
}

func TestBackgroundProvisioning(t *testing.T) {
	got := backgroundProvisionScript("content://dev.usbreverse.lab.diagnostics", "e30=")
	want := "content call --uri content://dev.usbreverse.lab.diagnostics --method provision --extra 'config:s:e30='\n"
	if got != want {
		t.Fatalf("background provision script\n got %q\nwant %q", got, want)
	}
	for output, want := range map[string]bool{
		"Result: Bundle[{result=started}]\n":           true,
		"Result: Bundle[{result=suppressed}]\n":        true,
		"Result: Bundle[{result=approval_required}]\n": false,
		"Result: Bundle[{result=failed}]\n":            false,
		"Error while accessing provider:x\n":           false,
		"":                                             false,
	} {
		if got := backgroundProvisioned(output); got != want {
			t.Errorf("backgroundProvisioned(%q) = %v, want %v", output, got, want)
		}
	}
}
