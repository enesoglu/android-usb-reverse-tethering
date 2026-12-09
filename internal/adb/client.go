//go:build windows || (linux && !android) || (darwin && !ios)

// Package adb owns ADB processes and mappings created by this application.
package adb

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

const Package = "dev.usbreverse.lab"

// PublicPackage is the independently signed public companion application.
const PublicPackage = "io.github.enesoglu.usbrelay"

// Device contains only the ADB fields required for device selection.
type Device struct {
	Transport string `json:"transport"`
	Serial    string `json:"serial"`
	Model     string `json:"model"`
	State     string `json:"state"`
}

// Provision contains the pinned transport configuration; its nonce is never put in a process argument.
type Provision struct {
	MTU        int    `json:"mtu,omitempty"`
	AttachID   string `json:"attachId"`
	Port       int    `json:"port"`
	Pin        string `json:"pin"`
	Nonce      string `json:"nonce"`
	DNS        string `json:"dns"`
	Background bool   `json:"background"`
}

// ErrForceStopped reports that Android marks the companion app as
// force-stopped, so it must not be started in the background.
var ErrForceStopped = errors.New("phone app was force-stopped; open it or connect manually")

// Client discovers ADB and never invokes a host shell. It holds no lock, so it
// can be copied or embedded; copies share the same Path.
type Client struct {
	AppPackage string
	// Path is the adb executable to run. Nil or empty means Find on each run.
	Path *ExePath
	APK  string
}

// ExePath is an adb executable path that one goroutine can change while others
// run commands with it.
type ExePath struct{ value atomic.Pointer[string] }

// NewExePath returns an ExePath holding path; an empty path means Find.
func NewExePath(path string) *ExePath {
	p := &ExePath{}
	p.Set(path)
	return p
}

// Set changes the path used by later commands.
func (p *ExePath) Set(path string) { p.value.Store(&path) }

// Get returns the current path, or "" for a nil or unset ExePath.
func (p *ExePath) Get() string {
	if p == nil {
		return ""
	}
	if v := p.value.Load(); v != nil {
		return *v
	}
	return ""
}

// adbPath returns the configured adb executable, or Find's result when none is set.
func (c *Client) adbPath() string {
	if path := c.Path.Get(); path != "" {
		return path
	}
	return Find()
}

func Find() string {

	for _, p := range candidates() {
		if !filepath.IsAbs(p) {
			continue
		}
		if info, e := os.Stat(p); e == nil && !info.IsDir() {
			return p
		}
	}
	p, err := exec.LookPath(executableName)
	if err != nil || !filepath.IsAbs(p) {
		return ""
	}
	return p
}
func (c *Client) run(ctx context.Context, input string, args ...string) (string, error) {
	path := c.adbPath()
	if !filepath.IsAbs(path) || !isADBName(filepath.Base(path)) {
		return "", errors.New(adbNotFound)
	}
	cmd := exec.CommandContext(ctx, path, args...)
	configureProcess(cmd)
	if input != "" {
		cmd.Stdin = strings.NewReader(input)
	}
	output, err := cmd.Output()
	if err != nil {
		return "", errors.New("ADB operation failed; check USB debugging and the device")
	}
	return string(output), nil
}

// ParseDevices is shared by discovery and deterministic selection tests.
func ParseDevices(output string) []Device {
	var result []Device
	for _, line := range strings.Split(output, "\n") {
		f := strings.Fields(line)
		if len(f) < 2 || f[0] == "List" {
			continue
		}
		if f[1] != "device" && f[1] != "unauthorized" && f[1] != "offline" {
			continue
		}
		d := Device{Serial: f[0], Model: "Android phone", State: f[1]}
		for _, field := range f[2:] {
			if strings.HasPrefix(field, "transport_id:") {
				d.Transport = strings.TrimPrefix(field, "transport_id:")
			}
			if strings.HasPrefix(field, "model:") {
				d.Model = strings.ReplaceAll(strings.TrimPrefix(field, "model:"), "_", " ")
			}
		}
		result = append(result, d)
	}
	return result
}
func (c *Client) List(ctx context.Context) ([]Device, error) {
	timeout, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	output, err := c.run(timeout, "", "devices", "-l")
	if err != nil {
		return nil, err
	}
	return ParseDevices(output), nil
}

var validSerial = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,160}$`)

// CheckUSB verifies that the selected transport is a directly attached phone.
func (c *Client) CheckUSB(ctx context.Context, device Device) error {
	if !validSerial.MatchString(device.Serial) {
		return errors.New("invalid device identifier")
	}
	transport, err := strconv.ParseUint(device.Transport, 10, 64)
	if err != nil || transport == 0 {
		return errors.New("ADB did not report a valid USB transport; update platform-tools and reconnect the phone")
	}
	path, err := c.run(ctx, "", "-t", device.Transport, "get-devpath")
	if err != nil || !usbSelection(path, device.Serial, func() (string, error) { return c.run(ctx, "", "-d", "get-serialno") }) {
		return errors.New("only a directly attached USB device can be paired")
	}
	return nil
}

// Prepare returns a lease that removes only its own reverse mapping.
func (c *Client) Prepare(ctx context.Context, device Device, config Provision, automatic bool) (func(), error) {
	timeout, cancel := context.WithTimeout(ctx, 70*time.Second)
	defer cancel()
	if err := c.CheckUSB(timeout, device); err != nil {
		return nil, err
	}
	base := []string{"-t", device.Transport}
	run := func(input string, args ...string) (string, error) {
		return c.run(timeout, input, append(append([]string{}, base...), args...)...)
	}
	// An exact installed-file hash avoids unnecessary package replacement. A
	// version string is never signature proof; changed APKs go through Android's
	// installer, which enforces signing-key compatibility.
	if automatic {
		state, err := run("", "shell", "dumpsys", "package", c.packageName())
		if err != nil {
			return nil, err
		}
		if regexp.MustCompile(`User 0:[^\n]*stopped=true`).MatchString(state) {
			return nil, ErrForceStopped
		}
	}
	verified := false
	if location, e := run("", "shell", "pm", "path", c.packageName()); e == nil {
		if path := installedAPKPath(location); path != "" {
			if remote, e := run("", "shell", "sha256sum", path); e == nil {
				if file, e := os.Open(c.APK); e == nil {
					hash := sha256.New()
					_, copyErr := io.Copy(hash, file)
					file.Close()
					fields := strings.Fields(remote)
					verified = copyErr == nil && len(fields) == 2 && fields[1] == path && fields[0] == hex.EncodeToString(hash.Sum(nil))
				}
			}
		}
	}
	if !verified {
		output, err := run("", "install", "-r", c.APK)
		if err != nil || !strings.Contains(output, "Success") {
			return nil, errors.New("could not verify/install the signed companion app; a different signing key or newer app may be installed")
		}
	}
	mapping := "tcp:" + strconv.Itoa(config.Port)
	if _, err := run("", "reverse", "--no-rebind", mapping, mapping); err != nil {
		return nil, errors.New("could not claim the ADB reverse mapping; check USB debugging or try again")
	}
	cleanup := func() {
		cleanupCtx, done := context.WithTimeout(context.Background(), 5*time.Second)
		defer done()
		c.run(cleanupCtx, "", append(base, "reverse", "--remove", mapping)...)
	}
	raw, _ := json.Marshal(config)
	encoded := base64.StdEncoding.EncodeToString(raw)
	// Only base64 enters the device shell. No session secret appears in host argv.
	script := fmt.Sprintf("am start -W -f 0x18000000 -n %s --es config '%s'\n", c.provisionComponent(), encoded)
	output, err := run(script, "shell", "sh")
	if err != nil || strings.Contains(output, "Exception") || strings.Contains(output, "Error:") || strings.Contains(output, "Warning: Activity not started") {
		cleanup()
		return nil, errors.New("companion provisioning failed; update the Android app")
	}
	return cleanup, nil
}

// Stop requests a graceful service disconnect without force-stopping the package.
func (c *Client) Stop(device Device) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c.run(ctx, "", "-t", device.Transport, "shell", "am", "start", "-W", "-f", "0x18000000", "-n", c.provisionComponent(), "--ez", "stop", "true")
}

// usbSelection authenticates a selected serial against ADB's USB transport.
func usbSelection(path, selected string, usbSerial func() (string, error)) bool {
	path = strings.TrimSpace(path)
	if strings.HasPrefix(path, "usb:") {
		return true
	}
	if path != "unknown" || selected == "" {
		return false
	}
	// Some ADB USB backends may not expose get-devpath. The -d selector
	// is enforced by ADB itself and fails closed on multiple attached USB devices.
	actual, err := usbSerial()
	return err == nil && strings.TrimSpace(actual) == selected
}

// installedAPKPath accepts a single base APK path with no device-shell metacharacters.
func installedAPKPath(output string) string {
	output = strings.TrimSpace(output)
	if strings.ContainsAny(output, "\r\n") || !strings.HasPrefix(output, "package:") {
		return ""
	}
	path := strings.TrimPrefix(output, "package:")
	if !regexp.MustCompile(`^/data/app/[A-Za-z0-9_./=+~\-]+/base\.apk$`).MatchString(path) || strings.Contains(path, "/../") {
		return ""
	}
	return path
}

func (c *Client) packageName() string {
	if c.AppPackage == PublicPackage {
		return PublicPackage
	}
	return Package
}
func (c *Client) provisionComponent() string {
	return c.packageName() + "/" + Package + ".ProvisionActivity"
}
