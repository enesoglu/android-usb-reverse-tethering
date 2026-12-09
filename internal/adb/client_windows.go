package adb

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
)

const executableName = "adb.exe"
const adbNotFound = "ADB not found; open Setup to download Google's platform tools"

func candidates() []string {
	local := os.Getenv("LOCALAPPDATA")
	return []string{
		filepath.Join(local, "UsbRelay", "tools", "platform-tools-"+managedToolsVersion, "platform-tools", executableName),
		filepath.Join(local, "Android", "Sdk", "platform-tools", executableName),
		filepath.Join(os.Getenv("ANDROID_HOME"), "platform-tools", executableName),
	}
}

func isADBName(name string) bool { return strings.EqualFold(name, executableName) }

func configureProcess(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
}
