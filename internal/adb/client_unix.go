//go:build (linux && !android) || (darwin && !ios)

package adb

import (
	"os"
	"os/exec"
	"path/filepath"
)

const executableName = "adb"
const adbNotFound = "ADB not found; add Android SDK Platform-Tools to PATH or pass -adb with an absolute path"

func candidates() []string {
	return []string{
		filepath.Join(os.Getenv("ANDROID_HOME"), "platform-tools", executableName),
		filepath.Join(os.Getenv("ANDROID_SDK_ROOT"), "platform-tools", executableName),
	}
}

func isADBName(name string) bool { return name == executableName }

func configureProcess(*exec.Cmd) {}
