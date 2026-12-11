//go:build windows

package adb

import (
	"context"
	"slices"
	"testing"
)

func TestUSBStateUsesSelectedSerial(t *testing.T) {
	fake := installFakeADB(t, map[string]fakeResult{
		fakeADBCommand("-d", "get-serialno"):                                         {Stdout: "synthetic-phone\n"},
		fakeADBCommand("-s", "synthetic-phone", "shell", "getprop", "sys.usb.state"): {Stdout: "rndis,adb\n"},
	})
	client := &Client{Path: NewExePath(fake.path)}
	state, err := client.USBState(context.Background(), "synthetic-phone")
	if err != nil || state != "rndis,adb" {
		t.Fatalf("USBState = %q, %v", state, err)
	}
	if calls := fake.calls(t); len(calls) != 2 ||
		!slices.Equal(calls[0].Args, []string{"-d", "get-serialno"}) ||
		!slices.Equal(calls[1].Args, []string{"-s", "synthetic-phone", "shell", "getprop", "sys.usb.state"}) {
		t.Fatalf("recorded %d ADB calls, want 2: %#v", len(calls), calls)
	}
}

func TestTetherCommandRejectsMismatchedSerial(t *testing.T) {
	fake := installFakeADB(t, map[string]fakeResult{
		fakeADBCommand("-d", "get-serialno"): {Stdout: "another-phone\n"},
	})
	client := &Client{Path: NewExePath(fake.path)}
	if _, err := client.USBState(context.Background(), "synthetic-phone"); err == nil {
		t.Fatal("a different USB serial was accepted")
	}
	calls := fake.calls(t)
	if len(calls) != 1 || !slices.Equal(calls[0].Args, []string{"-d", "get-serialno"}) {
		t.Fatalf("unexpected ADB calls: %#v", calls)
	}
}

func TestSetUSBFunctionRequestsSupportedMode(t *testing.T) {
	fake := installFakeADB(t, map[string]fakeResult{
		fakeADBCommand("-d", "get-serialno"):                                                    {Stdout: "synthetic-phone\n"},
		fakeADBCommand("-s", "synthetic-phone", "shell", "svc", "usb", "setFunctions", "rndis"): {},
	})
	client := &Client{Path: NewExePath(fake.path)}
	if err := client.SetUSBFunction(context.Background(), "synthetic-phone", "rndis"); err != nil {
		t.Fatalf("set USB function: %v", err)
	}
	calls := fake.calls(t)
	if len(calls) != 2 || !slices.Equal(calls[1].Args, []string{"-s", "synthetic-phone", "shell", "svc", "usb", "setFunctions", "rndis"}) {
		t.Fatalf("unexpected ADB calls: %#v", calls)
	}
}

func TestSetUSBFunctionRejectsUnsupportedMode(t *testing.T) {
	fake := installFakeADB(t, map[string]fakeResult{})
	client := &Client{Path: NewExePath(fake.path)}
	if err := client.SetUSBFunction(context.Background(), "synthetic-phone", "ecm"); err == nil {
		t.Fatal("unsupported USB function was accepted")
	}
	if calls := fake.calls(t); len(calls) != 0 {
		t.Fatalf("unsupported USB function reached adb: %#v", calls)
	}
}
