//go:build windows || (linux && !android) || (darwin && !ios)

package adb

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// The fake ADB executable is a copy of this test binary. It recognises itself
// by name and answers from a JSON script instead of touching a device. The hook
// runs in init so the testing package never parses synthetic ADB arguments.
const (
	fakeScriptEnv = "USB_RELAY_TEST_ADB_SCRIPT"
	fakeLogEnv    = "USB_RELAY_TEST_ADB_LOG"
)

func init() {
	if os.Getenv(fakeScriptEnv) == "" || !isADBName(filepath.Base(os.Args[0])) {
		return
	}
	os.Exit(fakeADBMain())
}

// fakeResult scripts one fake ADB invocation.
type fakeResult struct {
	Stdout string `json:"stdout"`
	Stderr string `json:"stderr"`
	Code   int    `json:"code"`
	// Hang blocks until the client kills the process.
	Hang bool `json:"hang"`
	// Next answers the following invocation with the same arguments.
	Next *fakeResult `json:"next"`
}

// fakeCall records one invocation the client under test performed.
type fakeCall struct {
	Args  []string `json:"args"`
	Stdin string   `json:"stdin"`
}

// A process argument cannot contain a NUL, so this key preserves every argument boundary.
func fakeADBCommand(args ...string) string { return strings.Join(args, "\x00") }

func fakeADBMain() int {
	raw, err := os.ReadFile(os.Getenv(fakeScriptEnv))
	if err != nil {
		return 97
	}
	var script map[string]fakeResult
	if err := json.Unmarshal(raw, &script); err != nil {
		return 98
	}
	args := os.Args[1:]
	input, _ := io.ReadAll(os.Stdin)
	repeats := 0
	if path := os.Getenv(fakeLogEnv); path != "" {
		if previous, err := readFakeCalls(path); err == nil {
			for _, call := range previous {
				if slices.Equal(call.Args, args) {
					repeats++
				}
			}
		}
		line, err := json.Marshal(fakeCall{Args: args, Stdin: string(input)})
		if err == nil {
			if file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600); err == nil {
				file.Write(append(line, '\n'))
				file.Close()
			}
		}
	}
	result, ok := script[fakeADBCommand(args...)]
	if !ok {
		os.Stdout.WriteString("fake adb: unscripted invocation\n")
		return 1
	}
	for ; repeats > 0 && result.Next != nil; repeats-- {
		result = *result.Next
	}
	if result.Hang {
		time.Sleep(time.Minute)
	}
	os.Stdout.WriteString(result.Stdout)
	os.Stderr.WriteString(result.Stderr)
	return result.Code
}

// fakeADB is an installed executable plus the log of calls it received.
type fakeADB struct {
	path string
	log  string
}

// installFakeADB copies the test binary to a temporary adb executable and
// scripts its responses. The client still crosses a real process boundary.
func installFakeADB(t *testing.T, script map[string]fakeResult) *fakeADB {
	t.Helper()
	source, err := os.Executable()
	if err != nil {
		t.Fatalf("locate test binary: %v", err)
	}
	image, err := os.ReadFile(source)
	if err != nil {
		t.Fatalf("read test binary: %v", err)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, executableName)
	if err := os.WriteFile(path, image, 0700); err != nil {
		t.Fatalf("install fake adb: %v", err)
	}
	raw, err := json.Marshal(script)
	if err != nil {
		t.Fatalf("encode fake script: %v", err)
	}
	scriptPath := filepath.Join(dir, "script.json")
	if err := os.WriteFile(scriptPath, raw, 0600); err != nil {
		t.Fatalf("write fake script: %v", err)
	}
	fake := &fakeADB{path: path, log: filepath.Join(dir, "calls.jsonl")}
	t.Setenv(fakeScriptEnv, scriptPath)
	t.Setenv(fakeLogEnv, fake.log)
	// The fake runs twice inside a two-second ADB deadline on Windows. Skip
	// the race detector's one-second exit delay in the child processes.
	t.Setenv("GORACE", strings.TrimSpace(os.Getenv("GORACE")+" atexit_sleep_ms=0"))
	return fake
}

// calls returns every invocation recorded so far, in order.
func (fake *fakeADB) calls(t *testing.T) []fakeCall {
	t.Helper()
	calls, err := readFakeCalls(fake.log)
	if err != nil {
		t.Fatalf("read fake adb log: %v", err)
	}
	return calls
}

func readFakeCalls(path string) ([]fakeCall, error) {
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var calls []fakeCall
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if line == "" {
			continue
		}
		var call fakeCall
		if err := json.Unmarshal([]byte(line), &call); err != nil {
			return nil, fmt.Errorf("decode line %q: %w", line, err)
		}
		calls = append(calls, call)
	}
	return calls, nil
}
