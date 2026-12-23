# USB Relay 0.5.0-alpha.4

USB Relay shares your computer's internet with Android over USB. This release makes the phone in use easier to find when several phones are attached or paired.

## What's changed

- The connected phone is listed first on the Connection and Your devices pages of the Windows app.
- The Windows app selects the active phone on the Connection page when it opens or another phone connects. A phone you pick yourself stays selected during reconnect attempts.
- `sha256sum -c SHA256SUMS.txt` now works on Linux. The checksum list previously used Windows line endings.

## Downloads

| Computer | Asset suffix |
| --- | --- |
| Windows x64 | `-windows-x64-setup.exe` or `-windows-x64-portable.zip` |
| Linux x86-64 | `-linux-x64-cli.tar.gz` |
| Linux ARM64 | `-linux-arm64-cli.tar.gz` |
| macOS Intel | `-macos-x64-cli.tar.gz` |
| macOS Apple silicon | `-macos-arm64-cli.tar.gz` |

Verify downloads with `SHA256SUMS.txt`. The standalone signed Android APK, build metadata, and corresponding source archive are available below.

[Windows setup](https://github.com/enesoglu/android-usb-reverse-tethering/blob/main/docs/INSTALLATION.md) · [Linux and macOS setup](https://github.com/enesoglu/android-usb-reverse-tethering/blob/main/docs/INSTALLATION-CLI.md) · [Verification and limits](https://github.com/enesoglu/android-usb-reverse-tethering/blob/main/docs/verification.md)

The terminal app was tested on Linux and macOS in CI with simulated ADB devices. Physical phone testing on these hosts remains pending. This release shares IPv4 TCP and UDP, requires Android 10 or newer, and supports one active phone. Throughput varies by USB link, phone, and network. Windows binaries are unsigned.

GPL-3.0-only, no warranty.
