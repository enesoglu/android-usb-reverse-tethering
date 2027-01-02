//go:build windows || (linux && !android) || (darwin && !ios)

// Package adb owns ADB processes and mappings created by this application.
package adb

import (
	"bytes"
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
	"slices"
	"strconv"
	"strings"
	"sync"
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
	// IPv6 lets the phone route IPv6 into the tunnel. Older companions ignore it.
	IPv6 bool `json:"ipv6,omitempty"`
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
	return runADB(ctx, c.adbPath(), input, args...)
}

func runADB(ctx context.Context, path, input string, args ...string) (string, error) {
	if !filepath.IsAbs(path) || !isADBName(filepath.Base(path)) {
		return "", errors.New(adbNotFound)
	}
	cmd := exec.CommandContext(ctx, path, args...)
	configureProcess(cmd)
	if input != "" {
		cmd.Stdin = strings.NewReader(input)
	}
	var output adbOutput
	cmd.Stdout = &output
	err := cmd.Run()
	if output.exceeded {
		return "", errADBOutputLimit
	}
	if err != nil {
		return "", errors.New("ADB operation failed; check USB debugging and the device")
	}
	return output.buffer.String(), nil
}

const maxADBOutput = 2 * 1024 * 1024

var errADBOutputLimit = errors.New("ADB response exceeded the size limit")

type adbOutput struct {
	buffer   bytes.Buffer
	exceeded bool
}

func (output *adbOutput) Write(data []byte) (int, error) {
	if len(data) > maxADBOutput-output.buffer.Len() {
		output.exceeded = true
		return 0, errADBOutputLimit
	}
	return output.buffer.Write(data)
}

// ParseDevices is shared by discovery and deterministic selection tests.
func ParseDevices(output string) []Device {
	var result []Device
	for _, line := range strings.Split(output, "\n") {
		f := strings.Fields(line)
		if len(f) < 2 || f[0] == "List" {
			continue
		}
		state := f[1]
		switch state {
		case "device", "unauthorized", "offline":
		case "no":
			// Linux adb can append punctuation and a udev explanation to this two-word state.
			if len(f) < 3 || strings.TrimRight(f[2], ";:,.") != "permissions" {
				continue
			}
			state = "no permissions"
		default:
			continue
		}
		d := Device{Serial: f[0], Model: "Android phone", State: state}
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
	return checkUSB(ctx, c.adbPath(), device)
}

func checkUSB(ctx context.Context, exe string, device Device) error {
	if !validSerial.MatchString(device.Serial) {
		return errors.New("invalid device identifier")
	}
	transport, err := strconv.ParseUint(device.Transport, 10, 64)
	if err != nil || transport == 0 {
		return errors.New("ADB did not report a valid USB transport; update platform-tools and reconnect the phone")
	}
	path, err := runADB(ctx, exe, "", "-t", device.Transport, "get-devpath")
	if err != nil || !usbSelection(path, device.Serial, func() (string, error) { return runADB(ctx, exe, "", "-d", "get-serialno") }) {
		return errors.New("only a directly attached USB device can be paired")
	}
	return nil
}

// Lease is a provisioned companion and its reverse mapping.
type Lease struct {
	// ReleaseMapping removes the reverse mapping and reports whether it is gone.
	// Established connections keep working. Later calls retry a failed removal.
	ReleaseMapping func() bool
	// Close stops the companion and removes the mapping if it still exists.
	Close func()
}

// Prepare claims a reverse mapping and provisions the companion.
// Provisioning and cleanup use the same executable even if Preferences change.
func (c *Client) Prepare(ctx context.Context, device Device, config Provision, automatic bool) (*Lease, error) {
	timeout, cancel := context.WithTimeout(ctx, 70*time.Second)
	defer cancel()
	exe := c.adbPath()
	if err := checkUSB(timeout, exe, device); err != nil {
		return nil, err
	}
	base := []string{"-t", device.Transport}
	run := func(input string, args ...string) (string, error) {
		return runADB(timeout, exe, input, append(append([]string{}, base...), args...)...)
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
		if timeout.Err() != nil {
			// ADB may have applied the claim before it was interrupted. A refusal
			// means the port belongs to another tool, so it is left alone.
			removeMapping(exe, base, mapping, false)
		}
		return nil, errors.New("could not claim the ADB reverse mapping; check USB debugging or try again")
	}
	var mu sync.Mutex
	claimed, released := true, false
	release := func() bool {
		mu.Lock()
		defer mu.Unlock()
		if !released {
			released = removeMapping(exe, base, mapping, claimed)
			claimed = false // A failed removal may still have been applied.
		}
		return released
	}
	raw, _ := json.Marshal(config)
	encoded := base64.StdEncoding.EncodeToString(raw)
	// Only base64 enters the device shell. No session secret appears in host argv.
	output, err := run(backgroundProvisionScript(c.providerURI(), encoded), "shell", "sh")
	if err == nil && backgroundProvisioned(output) {
		if !config.Background {
			// Show the controls for a connection started by hand. The VPN runs
			// without them, so a refused start (a pinned app) is not an error.
			run("", "shell", "am", "start", "-n", c.packageName()+"/"+Package+".MainActivity")
		}
	} else {
		output, err = run(provisionScript(c.provisionComponent(), encoded), "shell", "sh")
		if err != nil || strings.Contains(output, "Exception") || strings.Contains(output, "Error:") || strings.Contains(output, "Warning: Activity not started") {
			release()
			return nil, errors.New("companion provisioning failed; update the Android app")
		}
	}
	return &Lease{ReleaseMapping: release, Close: func() {
		stopCompanion(exe, device, c.providerURI())
		release()
	}}, nil
}

// removeMapping removes a reverse mapping and reports whether it is gone. When
// the claim is uncertain, it removes the mapping only if ADB lists the exact
// port pair, which leads to the port this session holds on the PC.
func removeMapping(exe string, base []string, mapping string, claimed bool) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	reverse := func(args ...string) (string, error) {
		return runADB(ctx, exe, "", slices.Concat(base, []string{"reverse"}, args)...)
	}
	for attempt := range 3 {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return false
			case <-time.After(200 * time.Millisecond):
			}
		}
		if !claimed {
			output, err := reverse("--list")
			if err != nil {
				continue
			}
			if !hasMapping(output, mapping) {
				return true
			}
		}
		if _, err := reverse("--remove", mapping); err == nil {
			return true
		}
		claimed = false
	}
	return false
}

// hasMapping reports whether "adb reverse --list" shows mapping on both ends.
// Each line ends with the phone port and the PC port.
func hasMapping(output, mapping string) bool {
	for line := range strings.Lines(output) {
		if fields := strings.Fields(line); len(fields) > 2 && fields[len(fields)-2] == mapping && fields[len(fields)-1] == mapping {
			return true
		}
	}
	return false
}

// stopCompanion requests a graceful disconnect without force-stopping the package.
func stopCompanion(exe string, device Device, uri string) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	runADB(ctx, exe, "", "-t", device.Transport, "shell", "content", "call", "--uri", uri, "--method", "stop")
}

// backgroundProvisionScript provisions through the companion's content provider.
// It opens no activity: Android refuses one while another app is pinned to the
// screen, and shows the unpin instructions on every attempt.
func backgroundProvisionScript(uri, encoded string) string {
	return fmt.Sprintf("content call --uri %s --method provision --extra 'config:s:%s'\n", uri, encoded)
}

// backgroundProvisioned reports whether the companion accepted the configuration.
// Anything else (VPN approval needed, an error) goes through ProvisionActivity.
func backgroundProvisioned(output string) bool {
	return strings.Contains(output, "{result=started}") || strings.Contains(output, "{result=suppressed}")
}

// launchFlags is FLAG_ACTIVITY_NEW_TASK | FLAG_ACTIVITY_MULTIPLE_TASK.
const launchFlags = "0x18000000"

// provisionScript starts ProvisionActivity without -W. The activity finishes in
// onCreate without drawing, so on some phones (seen on MIUI) am start -W waits
// until the 70 s limit or prints "Activity not started" even though the start
// worked. Without -W, am still prints real start errors, and a phone that never
// connects is caught by the session startup timeout.
func provisionScript(component, encoded string) string {
	return fmt.Sprintf("am start -f %s -n %s --es config '%s'\n", launchFlags, component, encoded)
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
func (c *Client) providerURI() string {
	return "content://" + c.packageName() + ".diagnostics"
}
func (c *Client) provisionComponent() string {
	return c.packageName() + "/" + Package + ".ProvisionActivity"
}
