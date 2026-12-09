# USB Relay 0.5.0-alpha.2

USB Relay now shares your computer's internet with Android over USB on Windows, Linux, and macOS.

## What's changed

- Linux and macOS have a foreground terminal app with explicit pairing, saved phone identities, and automatic reconnect for remembered phones.
- All four Linux and macOS packages include the signed Android companion and checksums. ADB is installed separately.
- The Windows app can switch between the computer's connection and Android USB tethering on compatible phones. Each phone's sharing mode is remembered separately, so unplugging a sharing phone leaves other phones free to connect.
- This release also improves tunnel startup, Android shutdown, and Windows installer updates.
- macOS forwards large IPv4 UDP datagrams through the same authenticated tunnel.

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
