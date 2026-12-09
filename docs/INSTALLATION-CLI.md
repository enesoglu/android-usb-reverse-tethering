# USB Relay on Linux and macOS

The terminal app shares your computer's Internet connection with an Android 10+ phone over USB. It supports Linux on x86-64 and ARM64 and macOS on Intel and Apple silicon. The connection runs in the foreground. The Windows setup assistant, tray, and **Use phone internet** mode are available in the Windows desktop app.

## Prepare the computer and phone

1. Install Go using the version in `go.mod`. Install [Android SDK Platform-Tools](https://developer.android.com/tools/releases/platform-tools) and put `adb` on `PATH`. On ARM64 Linux use your distribution's native ADB package if needed. USB access on Linux requires the device's udev rules and the appropriate group membership. [Android's USB setup guide](https://developer.android.com/studio/run/device.html#set-up).
2. From [USB Relay releases](https://github.com/enesoglu/android-usb-reverse-tethering/releases), download the signed asset ending in `-android.apk` and its release's `SHA256SUMS.txt`. Use the APK for the version listed in `version.json` when available.
3. Enable USB debugging on the phone, connect it with a data-capable cable, and approve the computer on the unlocked phone. Leave Android USB tethering off.

## Build and connect

From the source checkout, build the CLI and list ADB devices.

```sh
mkdir -p build
go build -o build/usb-relay-cli ./cmd/usb-relay-cli
./build/usb-relay-cli devices
```

Copy the first column of the chosen device as `SERIAL`. Use the hash listed for the APK in the release's checksum file. If your SDK is outside the usual search paths, add `-adb /absolute/path/to/adb` before the command.

```sh
./build/usb-relay-cli -apk /path/to/USB-Relay-android.apk -sha256 EXPECTED_HASH -remember connect SERIAL
```

On Android, tap **Connect securely** if prompted and approve the system VPN request. Keep the terminal open. Press Ctrl+C to disconnect and release the USB mapping.

Use `-remember` to save the phone's authenticated identity and allow it to reconnect on USB reattach while the process is running. For a one-time pairing, omit `-remember`. To clear a saved pairing, stop the running command and run `./build/usb-relay-cli forget SERIAL`. If the phone's key changes, verify the phone before clearing the saved pairing.

For a locally built development APK, add `-dev` before the command and provide its SHA-256. Development pairings use a separate directory. By default, the CLI stores identity and pairings in `$XDG_CONFIG_HOME/usb-relay` or `~/.config/usb-relay` on Linux and `~/Library/Application Support/usb-relay` on macOS. These files rely on owner-only filesystem permissions. To override the location, pass `-data` with an absolute path to a private directory on a local filesystem.

See [USB debugging safety](../README.md#usb-debugging-safety) and the [security model](security.md).
