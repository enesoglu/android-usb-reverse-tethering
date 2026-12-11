// USB Relay is a loopback-only userspace reverse-tethering server.
package main

import (
	"bufio"
	"bytes"
	"context"
	"flag"
	"net"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"
)

// The CLI tests re-run this test binary with the helper variable set, so the
// real main function executes in its own process and its exit codes, stderr and
// listener are observed without an attached phone.
const cliHelperEnv = "USB_RELAY_TEST_CLI_HELPER"

// syntheticToken is a 32-byte hex session token that only exists in this test.
const syntheticToken = "000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f"

func TestMain(m *testing.M) {
	if os.Getenv(cliHelperEnv) != "1" {
		os.Exit(m.Run())
	}
	// The CLI arguments follow a literal "--", so the testing package's flag
	// parsing never sees them. A fresh FlagSet lets main() parse them itself,
	// whether or not testing parsed its own flags before this hook.
	args := os.Args[1:]
	for index, arg := range args {
		if arg == "--" {
			os.Args = append([]string{os.Args[0]}, args[index+1:]...)
			break
		}
	}
	flag.CommandLine = flag.NewFlagSet(os.Args[0], flag.ExitOnError)
	main()
	os.Exit(0)
}

// isolatedEnv drops inherited session tokens so each helper process starts from
// a known state.
func isolatedEnv() []string {
	var result []string
	for _, entry := range os.Environ() {
		name, _, _ := strings.Cut(entry, "=")
		if strings.EqualFold(name, "URT_TOKEN") || strings.EqualFold(name, cliHelperEnv) {
			continue
		}
		result = append(result, entry)
	}
	return result
}

func cliCommand(t *testing.T, env map[string]string, args ...string) *exec.Cmd {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	t.Cleanup(cancel)
	cmd := exec.CommandContext(ctx, os.Args[0], append([]string{"--"}, args...)...)
	cmd.Env = append(isolatedEnv(), cliHelperEnv+"=1")
	for name, value := range env {
		cmd.Env = append(cmd.Env, name+"="+value)
	}
	return cmd
}

func runCLI(t *testing.T, env map[string]string, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	cmd := cliCommand(t, env, args...)
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	err := cmd.Run()
	if err == nil {
		return out.String(), errOut.String(), 0
	}
	exit, ok := err.(*exec.ExitError)
	if !ok {
		t.Fatalf("run CLI: %v", err)
	}
	return out.String(), errOut.String(), exit.ExitCode()
}

func TestPlaintextServerRequiresExplicitLabFlag(t *testing.T) {
	for _, test := range []struct {
		name string
		env  map[string]string
		args []string
	}{
		{name: "no arguments"},
		{name: "default port", args: []string{"-port", "0"}},
		{name: "valid token without the flag", env: map[string]string{"URT_TOKEN": syntheticToken}},
		{name: "invalid token without the flag", env: map[string]string{"URT_TOKEN": "zz"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			stdout, stderr, code := runCLI(t, test.env, test.args...)
			if code != 1 {
				t.Fatalf("exit code %d, want 1 (stderr %q)", code, stderr)
			}
			if !strings.Contains(stderr, "Use the secure desktop app") {
				t.Fatalf("stderr = %q, want the gated-plaintext message", stderr)
			}
			if strings.Contains(stdout, "listening") {
				t.Fatalf("plaintext server started without the flag: %q", stdout)
			}
		})
	}
}

func TestLabServerRequiresHexSessionToken(t *testing.T) {
	for _, token := range []string{"", "00", strings.Repeat("0", 62), strings.Repeat("0", 66), strings.Repeat("z", 64), syntheticToken[:63]} {
		t.Run(strconv.Quote(token), func(t *testing.T) {
			stdout, stderr, code := runCLI(t, map[string]string{"URT_TOKEN": token}, "-insecure-lab", "-port", "0")
			if code != 1 {
				t.Fatalf("exit code %d, want 1 (stderr %q)", code, stderr)
			}
			if !strings.Contains(stderr, "URT_TOKEN must be a 64-character hex session token") {
				t.Fatalf("stderr = %q, want the token validation message", stderr)
			}
			if strings.Contains(stdout, "listening") {
				t.Fatalf("server started with a rejected token: %q", stdout)
			}
		})
	}
}

func TestLabServerReportsLoopbackListenFailure(t *testing.T) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("occupy loopback port: %v", err)
	}
	defer listener.Close()
	port := listener.Addr().(*net.TCPAddr).Port
	stdout, stderr, code := runCLI(t, map[string]string{"URT_TOKEN": syntheticToken}, "-insecure-lab", "-port", strconv.Itoa(port))
	if code != 1 {
		t.Fatalf("exit code %d, want 1 (stdout %q, stderr %q)", code, stdout, stderr)
	}
	if !strings.Contains(stderr, "cannot listen on loopback") {
		t.Fatalf("stderr = %q, want the listen failure message", stderr)
	}
	if strings.Contains(stdout, "listening") {
		t.Fatalf("server claimed a listener it could not own: %q", stdout)
	}
}

func TestLabServerStartsOnFreeLoopbackPort(t *testing.T) {
	cmd := cliCommand(t, map[string]string{"URT_TOKEN": syntheticToken}, "-insecure-lab", "-port", "0")
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("capture stdout: %v", err)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatalf("start CLI: %v", err)
	}
	line := make(chan string, 1)
	go func() {
		text, _ := bufio.NewReader(stdout).ReadString('\n')
		line <- text
	}()
	select {
	case text := <-line:
		cmd.Process.Kill()
		cmd.Wait()
		if strings.TrimSpace(text) != "USB relay listening on loopback" {
			t.Fatalf("startup line %q, stderr %q", text, stderr.String())
		}
	case <-time.After(10 * time.Second):
		cmd.Process.Kill()
		cmd.Wait()
		t.Fatalf("CLI did not report a loopback listener: %s", stderr.String())
	}
}
