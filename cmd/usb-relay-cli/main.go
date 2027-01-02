//go:build (linux && !android) || (darwin && !ios)

// USB Relay CLI runs the secure reverse tunnel in the foreground.
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/enesoglu/android-usb-reverse-tethering/internal/adb"
	"github.com/enesoglu/android-usb-reverse-tethering/internal/identity"
	"github.com/enesoglu/android-usb-reverse-tethering/internal/manager"
	"github.com/enesoglu/android-usb-reverse-tethering/internal/private"
)

var version = "development"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, output, diagnostic io.Writer) error {
	flags := flag.NewFlagSet("usb-relay-cli", flag.ContinueOnError)
	flags.SetOutput(diagnostic)
	flags.Usage = func() {
		fmt.Fprintln(diagnostic, "Usage: usb-relay-cli [options] devices | paired | connect SERIAL | forget SERIAL")
		group := func(heading string, names ...string) {
			fmt.Fprintln(diagnostic, "\n"+heading)
			for _, name := range names {
				value, description := flag.UnquoteUsage(flags.Lookup(name))
				if value != "" {
					value = " " + value
				}
				fmt.Fprintf(diagnostic, "  -%s%s\n    \t%s\n", name, value, description)
			}
		}
		group("General:", "version")
		group("Devices and connect:", "adb")
		group("Paired, connect, and forget:", "data", "dev")
		group("Connect only:", "apk", "sha256", "remember", "ipv6")
		fmt.Fprintln(diagnostic, "\nFrom an extracted release: ./usb-relay-cli connect SERIAL")
	}
	showVersion := flags.Bool("version", false, "print the CLI version and exit")
	adbPath := flags.String("adb", "", "absolute path to adb (default: Android SDK or PATH)")
	dataDir := flags.String("data", "", "absolute path to the private state directory")
	apk := flags.String("apk", "", "path to the signed companion APK (default: next to the CLI; required for -dev)")
	checksum := flags.String("sha256", "", "expected APK SHA-256 (default: bundled SHA256SUMS.txt; required with -apk or -dev)")
	remember := flags.Bool("remember", false, "keep this phone's identity and reconnect on USB reattach")
	ipv6 := flags.Bool("ipv6", false, "allow IPv6 for this connection if the computer has a public IPv6 connection")
	development := flags.Bool("dev", false, "use the development companion package and default development state directory")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if *showVersion {
		_, err := fmt.Fprintln(output, "usb-relay-cli", version)
		return err
	}
	if flags.NArg() == 1 && flags.Arg(0) == "devices" {
		client := &adb.Client{Path: adb.NewExePath(*adbPath)}
		devices, err := client.List(ctx)
		if err != nil {
			return err
		}
		if len(devices) == 0 {
			fmt.Fprintln(output, "No ADB devices found. Connect the phone by USB and approve USB debugging.")
		}
		permissionDenied := false
		for _, device := range devices {
			fmt.Fprintf(output, "%q\t%s\t%q\n", device.Serial, device.State, device.Model)
			if device.State == "no permissions" {
				permissionDenied = true
			}
		}
		if permissionDenied {
			fmt.Fprintln(diagnostic, "Check Linux USB permissions (udev rules and group membership), then reconnect the phone.")
		}
		return nil
	}
	action, serial := flags.Arg(0), flags.Arg(1)
	listPaired := action == "paired" && flags.NArg() == 1
	withSerial := (action == "connect" || action == "forget") && flags.NArg() == 2 && serial != ""
	if !listPaired && !withSerial {
		flags.Usage()
		return errors.New("choose devices, paired, connect SERIAL, or forget SERIAL")
	}
	if action == "connect" && (*apk == "" || *checksum == "") {
		// Never silently substitute the public companion for an explicit override
		// or a development build, even if a flag was provided with an empty value.
		explicit := false
		flags.Visit(func(f *flag.Flag) {
			if f.Name == "apk" || f.Name == "sha256" {
				explicit = true
			}
		})
		if explicit || *development {
			return errors.New("connect requires -apk and -sha256 for the signed companion")
		}
		exe, err := os.Executable()
		if err != nil {
			return err
		}
		exe, err = filepath.EvalSymlinks(exe)
		if err != nil {
			return err
		}
		*apk, *checksum, err = bundledCompanion(filepath.Dir(exe))
		if err != nil {
			return fmt.Errorf("cannot locate the bundled companion: %w; alternatively, supply -apk and -sha256", err)
		}
	}
	if *dataDir == "" {
		base, err := os.UserConfigDir()
		if err != nil {
			return err
		}
		name := "usb-relay"
		if *development {
			name += "-dev"
		}
		*dataDir = filepath.Join(base, name)
	}
	if !filepath.IsAbs(*dataDir) {
		return errors.New("private data directory must be an absolute path")
	}
	if !listPaired {
		lock, err := private.Lock(*dataDir)
		if err != nil {
			return err
		}
		defer lock.Close()
	}

	path := filepath.Join(*dataDir, "settings"+private.Extension)
	config := manager.DefaultConfig()
	if err := private.Load(path, &config); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("could not load saved pairings: %w", err)
	}
	if listPaired {
		if len(config.Trusted) == 0 {
			_, err := fmt.Fprintln(output, "No saved pairings.")
			return err
		}
		for _, phone := range config.Trusted {
			date := "unknown"
			if !phone.PairedAt.IsZero() {
				date = phone.PairedAt.UTC().Format(time.RFC3339)
			}
			if _, err := fmt.Fprintf(output, "%q\t%q\t%s\n", phone.Serial, phone.Model, date); err != nil {
				return err
			}
		}
		return nil
	}
	save := func(value manager.Config) error { return private.Save(path, value) }
	trusted := false
	for _, phone := range config.Trusted {
		if phone.Serial == serial && phone.Pin != "" {
			trusted = true
			break
		}
	}
	if action == "forget" {
		if !trusted {
			return errors.New("no saved pairing for that serial")
		}
		controller := manager.New(nil, identity.Identity{}, config, save)
		if err := controller.Forget(serial); err != nil {
			return err
		}
		fmt.Fprintln(output, "Saved pairing removed.")
		return nil
	}

	packageName := adb.PublicPackage
	if *development {
		packageName = adb.Package
	}
	bundle, err := stageCompanion(*dataDir, *apk, *checksum)
	if err != nil {
		return err
	}
	defer os.Remove(bundle)
	client := &selectedADB{Client: adb.Client{Path: adb.NewExePath(*adbPath), APK: bundle, AppPackage: packageName}, serial: serial}
	devices, err := client.List(ctx)
	if err != nil {
		return err
	}
	if len(devices) == 0 {
		return errors.New("selected phone was not found; check the cable and run devices")
	}
	if devices[0].State != "device" {
		return errors.New("selected phone is unavailable; approve USB debugging and check the USB permissions")
	}
	check, cancel := context.WithTimeout(ctx, 5*time.Second)
	err = client.CheckUSB(check, devices[0])
	cancel()
	if err != nil {
		return err
	}
	host, err := identity.LoadOrCreate(*dataDir)
	if err != nil {
		return fmt.Errorf("could not load the desktop identity: %w", err)
	}
	config.Settings.AutoConnect = trusted || *remember
	config.Settings.AllowIPv6 = *ipv6
	controller := manager.New(client, host, config, save)
	return connect(ctx, output, controller, serial, *remember, trusted)
}

// bundledCompanion reads only the fixed filenames placed next to the executable
// by scripts/package-cli.py. stageCompanion still verifies the actual APK bytes.
func bundledCompanion(dir string) (string, string, error) {
	const apkName = "usb-transfer-lab.apk"
	apk := filepath.Join(dir, apkName)
	sums := filepath.Join(dir, "SHA256SUMS.txt")
	for _, name := range []string{apk, sums} {
		info, err := os.Lstat(name)
		if err != nil {
			return "", "", err
		}
		if !info.Mode().IsRegular() {
			return "", "", fmt.Errorf("%s is not a regular file", name)
		}
	}
	file, err := os.Open(sums)
	if err != nil {
		return "", "", err
	}
	defer file.Close()

	var checksum string
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) != 2 || strings.TrimPrefix(fields[1], "*") != apkName {
			continue
		}
		if checksum != "" {
			return "", "", fmt.Errorf("multiple %s entries in %s", apkName, sums)
		}
		checksum = fields[0]
	}
	if err := scanner.Err(); err != nil {
		return "", "", err
	}
	if checksum == "" {
		return "", "", fmt.Errorf("no %s entry in %s", apkName, sums)
	}
	return apk, checksum, nil
}

func connect(ctx context.Context, output io.Writer, controller *manager.Manager, serial string, remember, trusted bool) error {
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		controller.Run(ctx)
	}()
	defer func() {
		cancel()
		<-done
	}()

	fmt.Fprintln(output, "Keep this terminal open. Press Ctrl+C to disconnect.")
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	initial := time.NewTimer(7 * time.Second)
	defer initial.Stop()
	initialDeadline := initial.C
	started := false
	message := ""
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-initialDeadline:
			return errors.New("selected phone disappeared before connecting; reconnect it over USB and try again")
		case <-ticker.C:
			snapshot := controller.Snapshot()
			if !started {
				if !trusted && len(snapshot.Devices) != 0 {
					if err := controller.Connect(serial, remember); err != nil {
						return err
					}
					started, initialDeadline = true, nil
					continue
				}
				if trusted && (len(snapshot.Devices) != 0 || snapshot.Serial == serial) {
					started, initialDeadline = true, nil
				}
			}
			switch snapshot.State {
			case "error", "security_error", "approval_required":
				return errors.New(snapshot.Message)
			case "adb_unavailable":
				if !started {
					return errors.New(snapshot.Message)
				}
			case "disconnected", "reconnecting":
				if started && !trusted && !remember {
					fmt.Fprintln(output, snapshot.Message)
					return nil
				}
			}
			if snapshot.Message != message {
				message = snapshot.Message
				fmt.Fprintln(output, message)
			}
		}
	}
}

type selectedADB struct {
	adb.Client
	serial string
}

func (a *selectedADB) List(ctx context.Context) ([]adb.Device, error) {
	devices, err := a.Client.List(ctx)
	if err != nil {
		return nil, err
	}
	var selected []adb.Device
	for _, device := range devices {
		if device.Serial == a.serial {
			if len(selected) != 0 {
				return nil, errors.New("more than one ADB transport has that serial; disconnect the duplicate")
			}
			selected = append(selected, device)
		}
	}
	return selected, nil
}

var errPhoneSharing = errors.New("switching to the phone's internet is available in the Windows desktop app")

func (*selectedADB) USBState(context.Context, string) (string, error) {
	return "", errPhoneSharing
}

func (*selectedADB) SetUSBFunction(context.Context, string, string) error {
	return errPhoneSharing
}

func (*selectedADB) TetherInternet(context.Context, string) (bool, bool) {
	return false, false
}

func (*selectedADB) TetherInterface(context.Context, string) (uint32, error) {
	return 0, errPhoneSharing
}

func (*selectedADB) InterfaceBytes(uint32) (uint64, uint64, error) {
	return 0, 0, errPhoneSharing
}
