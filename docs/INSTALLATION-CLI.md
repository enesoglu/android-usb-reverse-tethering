# USB Relay on Linux and macOS

The terminal app shares your computer's internet connection with an Android 10+ phone over USB. Keep the terminal open while connected.

## Download and verify

Download the archive that matches your computer and the release's `SHA256SUMS.txt` from [GitHub Releases](https://github.com/enesoglu/android-usb-reverse-tethering/releases).

| Computer | Archive suffix |
| --- | --- |
| Linux x86-64 | `-linux-x64-cli.tar.gz` |
| Linux ARM64 | `-linux-arm64-cli.tar.gz` |
| macOS Intel | `-macos-x64-cli.tar.gz` |
| macOS Apple silicon | `-macos-arm64-cli.tar.gz` |

Run `sha256sum ARCHIVE.tar.gz` on Linux or `shasum -a 256 ARCHIVE.tar.gz` on macOS. Compare it to the entry for the archive in the release checksum file. Extract into a new directory.

```sh
mkdir usb-relay
tar -xzf ARCHIVE.tar.gz -C usb-relay
cd usb-relay
```

The package contains `usb-relay-cli`, the signed Android APK, and an internal checksum file. Go is only required to build from source. The macOS executable is not Apple-notarized. If macOS blocks it, check the downloaded archive against the official release checksum and follow [Apple's guidance](https://support.apple.com/en-us/102445).

On the unreleased branch, `./usb-relay-cli -version` shows the CLI version without starting ADB or connecting a phone. Packaged builds show the release version. A plain `go build` shows `development`.

## Connect

1. Install [Android SDK Platform-Tools](https://developer.android.com/tools/releases/platform-tools) and put `adb` on `PATH`. On Linux, install the distribution's native ADB package if needed and set up its USB permissions. [Android USB setup guide](https://developer.android.com/studio/run/device.html#set-up).
2. Enable USB debugging on the phone. Connect it using a data cable and approve the computer on the unlocked phone. Leave Android USB tethering off.
3. Run `./usb-relay-cli devices` and use the first column of the chosen device as `SERIAL`.

With an unreleased build containing bundled companion discovery, run this from the verified, extracted release directory:

```sh
./usb-relay-cli connect SERIAL
```

The CLI looks for `usb-transfer-lab.apk` and `SHA256SUMS.txt` next to its executable, not in the current working directory. It checks the APK against its exact entry in that file before using it. For 0.5.0-alpha.6, or to provide the files explicitly, use both flags:

```sh
APK_SHA256=$(awk '$2 == "usb-transfer-lab.apk" {print $1}' SHA256SUMS.txt)
./usb-relay-cli -apk usb-transfer-lab.apk -sha256 "$APK_SHA256" -remember connect SERIAL
```

On Android, open **USB Relay**, tap **Connect** if prompted and approve the system VPN request. Press Ctrl+C in the terminal to disconnect and release the USB mapping. If Android force-stops the companion, open it and run the connect command again.

Use `-remember` to save the phone's authenticated identity and enable reconnection while the process is running. Omit it for a one-time pairing.

In an unreleased build, `./usb-relay-cli paired` lists each saved serial, model, and pairing time (UTC), even when the phones are unplugged. It only reads the settings; it does not use ADB. Use `-dev` or `-data /absolute/path` before `paired` to select the same state directory used for the connection.

To remove a saved pairing, stop the connection and run `./usb-relay-cli forget SERIAL`. If the phone's key changes, verify the phone before forgetting it. Add `-adb /absolute/path/to/adb` before the command to select an SDK installation directly. Add `-ipv6` before the command to reach IPv6-only sites and services when the computer has a public IPv6 connection. IPv6 stays off without it. The CLI uses the default DNS and private-network policy. See the [security model](https://github.com/enesoglu/android-usb-reverse-tethering/blob/main/docs/security.md#operational-limits) for which destinations are blocked.

### Linux: when the phone is missing or unavailable

Run these as your normal user:

```sh
lsusb
adb devices -l
```

- **No phone in `lsusb`:** unplug and reconnect the phone. Try a known data cable and another USB port.
- **`unauthorized`:** unlock the phone and approve the USB debugging prompt for this computer.
- **`no permissions`:** Linux sees the phone, but your user cannot access its USB device. On Ubuntu, check your groups with `id -nG` and follow the [Android USB setup guide](https://developer.android.com/studio/run/device.html#set-up) for the `plugdev` group and the [Android udev rules package](https://packages.ubuntu.com/noble/android-sdk-platform-tools-common). If you changed group membership, log out and back in. Other distributions may package the rules differently. Development builds of `usb-relay-cli devices` show this state too; older builds may omit the phone.

After fixing permissions, reconnect the phone. When you can interrupt other ADB sessions, restart ADB as the same user and check again:

```sh
adb kill-server
adb devices -l
```

Do not run ADB as root. Only a phone listed as `device` is ready to connect.

## Build from source

Install the Go version in `go.mod` and run `go build -o build/usb-relay-cli ./cmd/usb-relay-cli`. Use the matching signed APK and the SHA-256 listed for that APK in the release checksum file. For a development APK, pass `-dev -apk /path/to/development.apk -sha256 CHECKSUM` before `connect SERIAL`. Development builds require explicit APK and checksum flags.

The CLI stores identity and pairings in `$XDG_CONFIG_HOME/usb-relay` or `~/.config/usb-relay` on Linux and `~/Library/Application Support/usb-relay` on macOS. The files are restricted to the current user. Development files use a separate directory. To override it, pass `-data` with an absolute path to a private directory on a local filesystem.

See [USB debugging safety](https://github.com/enesoglu/android-usb-reverse-tethering#usb-debugging-safety) and the [security model](https://github.com/enesoglu/android-usb-reverse-tethering/blob/main/docs/security.md).
