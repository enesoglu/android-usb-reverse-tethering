# USB Relay 0.5.0-alpha.6

USB Relay shares your computer's internet with Android over USB. This release speeds up downloads on the phone.

## What's changed

- Phone downloads are faster on fast USB links. The Android app now decrypts the tunnel and writes VPN packets on separate threads, so one busy CPU core no longer holds up both.

In our Speedtest runs on a gigabit internet connection, the phone reached more than 900 Mbps in both directions, about as fast as the computer. The internet connection was the limit, and faster ones have not been tested. Results vary with the cable, USB port, phone and network. [Speed tests and limits](https://github.com/enesoglu/android-usb-reverse-tethering/blob/main/docs/verification.md#performance).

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
