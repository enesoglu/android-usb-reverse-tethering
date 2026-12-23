# USB Relay 0.5.0-alpha.5

USB Relay shares your computer's internet with Android over USB. This release speeds up downloads on the phone.

## What's changed

- Phone downloads are faster on fast USB links. The Android app now decrypts the tunnel and writes VPN packets on separate threads, so one busy CPU core no longer holds up both.

On a Samsung Galaxy S23 Ultra over a SuperSpeed USB connection, four local downloads through the VPN rose from 577–613 Mbps to 901–990 Mbps. A single download rose from 533–572 Mbps to 619–677 Mbps. These tests used development builds, one phone, and one Windows PC, with files served by that PC. Internet speed also depends on your connection.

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
