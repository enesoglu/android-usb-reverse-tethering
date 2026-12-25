# USB Relay — Android USB Reverse Tethering

**Share your computer's internet connection with an Android phone over USB. No root or Wi-Fi hotspot required.**

[Project website](https://projects.enesoglu.com/android-usb-reverse-tethering/) · [Download USB Relay](https://github.com/enesoglu/android-usb-reverse-tethering/releases) · [Windows installation](docs/INSTALLATION.md) · [Linux and macOS installation](docs/INSTALLATION-CLI.md) · [Troubleshooting](docs/INSTALLATION.md#troubleshooting) · [Security](SECURITY.md) · [GPLv3 license](LICENSE)

[![CI](https://github.com/enesoglu/android-usb-reverse-tethering/actions/workflows/ci.yml/badge.svg)](https://github.com/enesoglu/android-usb-reverse-tethering/actions/workflows/ci.yml)
![License: GPLv3](https://img.shields.io/badge/license-GPLv3-blue.svg)
![Windows x64](https://img.shields.io/badge/desktop-Windows%20x64-0078d4)
![Android 10+](https://img.shields.io/badge/phone-Android%2010%2B-3ddc84)

USB Relay is a free, open-source **reverse tethering** app: use your computer's Ethernet or Wi-Fi internet on your Android phone through a data-capable USB cable. It is useful for **internet over USB**, **PC-to-Android internet sharing**, and **Ethernet-to-Android connectivity** when the phone's Wi-Fi is unavailable or unreliable.

> **Public alpha:** download the Windows desktop app or the Linux and macOS terminal app. Throughput depends on the negotiated USB link, device scheduling and network conditions; a minimum speed or broad device compatibility is not guaranteed. [Current limitations](docs/verification.md). Main-branch changes awaiting a download appear under [Unreleased](CHANGELOG.md#unreleased).

![Windows to Android USB reverse tethering GUI with paired phones and connection controls](docs/images/desktop-preview.png)
*Interface preview with sample device and traffic data; the displayed rates are not benchmark claims.*

## Download USB Relay

| Computer | Release asset | Setup |
| --- | --- | --- |
| Windows x64 | **winget**, **Setup.exe** or **Portable.zip** | [Windows guide](docs/INSTALLATION.md) |
| Linux x86-64 or ARM64 | **linux-x64-cli.tar.gz** or **linux-arm64-cli.tar.gz** | [Terminal guide](docs/INSTALLATION-CLI.md) |
| macOS Intel or Apple silicon | **macos-x64-cli.tar.gz** or **macos-arm64-cli.tar.gz** | [Terminal guide](docs/INSTALLATION-CLI.md) |

Get the package and its checksum file from [GitHub Releases](https://github.com/enesoglu/android-usb-reverse-tethering/releases). Each platform package includes the signed Android companion. Linux and macOS require ADB on the computer.

## Download and connect on Windows

Install with [winget](https://learn.microsoft.com/windows/package-manager/winget/), then continue from step 2:

```powershell
winget install --id Enesoglu.USBRelay -e
```

The winget version can lag behind GitHub Releases while Microsoft reviews an update. To download the installer yourself:

1. Open [Releases](https://github.com/enesoglu/android-usb-reverse-tethering/releases) and download the **Windows x64 Setup.exe**. Use the portable ZIP if you prefer not to install.
2. Run setup if you downloaded it, then open **USB Relay** from the Start menu. The Windows runtime is included; you do not need Android Studio, Java, Python, Go, or a separate .NET installation.
3. Follow **Setup help** to obtain Google platform tools or select an existing `adb.exe`.
4. On the phone, enable **Developer options → USB debugging**, connect the cable, unlock it, and approve your computer. See [how to use USB debugging safely](#usb-debugging-safety).
5. Select the phone on Windows and click **Trust & connect**. The Windows app installs the Android companion automatically.
6. On Android, tap **Connect securely** and approve the system VPN prompt the first time.

**[Read the complete computer-and-phone guide →](docs/INSTALLATION.md)** It covers Samsung settings, USB authorization, VPN approval, startup, reconnect, updates, uninstalling, and common problems. An offline `START-HERE.html` guide is also included in every Windows package.

## Everyday features

- Native Windows desktop app with a live traffic display and paired-device list.
- Optional **Start with Windows**, **Start minimized to the system tray**, minimize-to-tray, and close-to-tray behavior.
- Automatic reconnect for previously trusted phones, including USB detach/reattach.
- Explicit first pairing and changed-key protection; a serial number alone does not establish trust.
- Rootless Android VPN with TLS 1.3 mutual authentication.
- Speeds that can match the computer's own gigabit internet connection on fast USB links. [Results vary](docs/verification.md#performance).
- Automatic companion installation and update from the verified desktop bundle.
- Optional, consent-gated Google platform-tools download with a pinned SHA-256.
- Per-user Windows installation and a self-contained portable alternative.

## Reverse tethering, USB tethering, and hotspot sharing

| Term | Direction | Supported here? |
| --- | --- | --- |
| USB reverse tethering / internet over USB | Computer internet → Android phone | Yes |
| Ordinary USB tethering / mobile-data sharing | Phone internet → computer | **Use phone internet** on compatible, paired phones |
| Wi-Fi or mobile hotspot | Phone internet → nearby Wi-Fi devices | No; this app is a cable-based hotspot alternative for the opposite direction |
| USB file transfer / MTP | Files between devices | No; this project shares an internet connection |

For automatic PC → Android reverse tethering, leave Android's **USB tethering** switch off and connect the PC to the internet over Ethernet or Wi-Fi.

With a paired phone connected, click **Use phone internet** in USB Relay to start Android USB tethering. Click **Use PC internet** to close tethering and reconnect the selected phone to the PC's internet over the same cable. USB Relay remembers the sharing mode for each phone. A different phone can connect immediately while the previous phone is unplugged. USB Relay requires USB debugging to switch both ways. Compatibility depends on the phone, carrier, and Windows USB driver. Check that the phone has working mobile data or Wi-Fi before switching. If Windows still prefers a different connection, disconnect that connection in Windows to use the phone.

You can also start tethering directly from Android's hotspot settings with USB debugging off. [Android's USB tethering instructions](https://support.google.com/android/answer/9059108).

## Frequently asked questions

### How do I share Windows PC internet with Android over USB-C?

Install USB Relay on Windows, enable Android USB debugging, authorize the PC, and choose **Trust & connect**. The desktop installs the companion APK. Approve Android's VPN prompt on the phone. Follow the [complete installation guide](docs/INSTALLATION.md) for each screen.

### Can I use Ethernet internet on my phone without Wi-Fi or root?

Yes. The computer can use Ethernet or Wi-Fi, and the phone receives that connection over a data-capable USB-A or USB-C cable. Root is not required. USB-C alone does not guarantee a particular data rate.

### Is USB Relay a free Tetrd alternative or a Gnirehtet GUI?

USB Relay is a free GPLv3 Windows reverse-tethering alternative with its own Go/gVisor backend and Android companion. It does not wrap Gnirehtet. It is an early public alpha with a smaller test matrix; compare the documented limits before choosing it.

### Can it replace my mobile hotspot or share phone data with a PC?

USB Relay shares **PC internet to Android** by default. **Use phone internet** switches supported phones to Android USB tethering so the PC can use the phone's connection.

### Will my gigabit connection reach gigabit speeds on Android?

It can. In our Ookla Speedtest runs on a gigabit internet connection, the phone reached more than 900 Mbps in both directions, about as fast as the computer itself. The internet connection was the limit in those tests, so they do not show the highest speed USB Relay can reach. The USB transport has room for more, but faster internet connections have not been tested yet.

Results vary between runs and depend on the cable, USB port, phone, internet connection and test server. No fixed speed is guaranteed. See the [speed tests and limits](docs/verification.md#performance) and [how the data path works](docs/reverse-tethering-engineering.md).

### Will a paired phone reconnect automatically?

Yes, after initial pairing and Android authorization, a trusted phone can reconnect when USB returns. Windows startup and tray options are available. If Android force-stopped the companion, open it and select **Connect** on the computer or reconnect the cable. Android permission revocation, OEM power policies or another VPN can also require action on the phone.

## Alternatives compared

This feature comparison uses upstream documentation, checked on 2026-11-16. It is not a speed or reliability ranking; third-party wrappers may add their own interfaces.

| Feature | USB Relay | Gnirehtet | Tetrd | SimpleRT |
| --- | --- | --- | --- | --- |
| Open-source license | GPL-3.0-only | Apache-2.0 | No public source license identified | GPL-3.0-or-later |
| Cost | Free | Free | Free trial, then paid options | Free |
| Rootless Android | Yes | Yes | Yes | Yes |
| Windows desktop | Native GUI | Official CLI | Desktop application | Windows support under research |
| Initial setup | Guided; Android USB/VPN approvals | ADB and command/script | Desktop + Android setup | Console / system networking setup |
| USB debugging | Required | Required | Required on Windows | Not required |
| Platform focus | Windows x64 GUI; Linux and macOS CLI | Windows, Linux, macOS | Windows, Linux, macOS | Linux, macOS |
| Current caution | Public alpha; limited device testing | Upstream says not actively maintained | Commercial terms apply | Check upstream platform requirements |

Sources: [Gnirehtet README](https://github.com/Genymobile/gnirehtet), [Tetrd developer listing](https://play.google.com/store/apps/details?id=com.robskie.tether&hl=en), [SimpleRT README](https://github.com/robinpaulson/SimpleRT). Android security approvals mean none should be advertised as permission-free one-click setup.

If you are looking for a **gnirehtet GUI** or a **Tetrd alternative**, this is an independent early-stage project with its own implementation. The alpha performance limits below remain important.

## Requirements and current limits

- Windows x64; tested on Windows 11. Windows 10 is not part of the verified device matrix. Linux and macOS have a [terminal app](docs/INSTALLATION-CLI.md) for x86-64 and ARM64. The phone companion requires Android.
- Android 10 or newer, a data-capable cable, and USB-debugging authorization. Some Windows devices need an official OEM ADB driver.
- One active phone. On Windows backends without USB device-path reporting, connect only one Android USB device to avoid ambiguous selection.
- IPv4 TCP and UDP. General IPv6 forwarding and ICMP/ping are not implemented.
- Android allows one active VPN per profile; this connection replaces another phone VPN.
- Some apps require a Wi-Fi/cellular transport even when a VPN provides working internet.
- Windows downloads are currently **not Authenticode-signed**. Verify the repository and release checksums; never disable antivirus or organization policies to run them.

The app installs no network adapter, changes no Windows routing or Internet Connection Sharing settings, and does not require administrator rights for its own per-user installation. An optional OEM USB driver is separate and may require administrator approval.

## Security and privacy

The USB tunnel uses TLS 1.3, pinned public keys, and a fresh session nonce. Windows protects identity and pairing files with current-user DPAPI. Linux and macOS use owner-only filesystem permissions. Android keeps its client key in Keystore. Private-network destinations are blocked by default, and the PC itself stays blocked when LAN access is enabled. The app also treats carrier NAT space (`100.64.0.0/10`) as private and refreshes the list of PC addresses during the session. The app has no telemetry, accounts, cloud relay, or advertising.

This is **not an anonymity VPN**: phone traffic leaves through the computer's internet connection. Android may fall back to Wi-Fi or mobile data after disconnection unless you configure and verify its **Always-on VPN / Block connections without VPN** policy. No independent audit or certification is claimed. See the [threat model](docs/security.md), [privacy notes](PRIVACY.md), and [security reporting policy](SECURITY.md).

### USB debugging safety

> **Turn off USB debugging when you finish using USB Relay.** The current reverse tethering session and automatic reconnect both need it. Only approve the Android debugging prompt on a computer you trust. For one-time use, leave **Always allow from this computer** unchecked. If you no longer trust a previously approved computer, use **Revoke USB debugging authorizations** in Android Developer options.

Android authorizes the computer's ADB key. The shared ADB server can accept commands from other local processes, which may use the authorized connection to run shell commands or install apps. USB Relay's TLS protects the tunnel between the phone and PC. Any traffic that lacks its own end-to-end encryption can still be read on the PC.

To keep ADB off the LAN, leave **Wireless debugging** and legacy ADB-over-TCP disabled, and keep the Windows ADB server on loopback. A compromised authorized PC can still use the USB connection. [Android ADB guide](https://developer.android.com/tools/adb) · [ADB server defaults](https://android.googlesource.com/platform/packages/modules/adb/+/refs/heads/main/docs/user/adb.1.md) · [ADB over Wi-Fi](https://android.googlesource.com/platform/packages/modules/adb/+/refs/heads/main/docs/dev/adb_wifi.md).

Google platform tools are **not mirrored in this repository or bundled in releases**. The setup assistant downloads the pinned archive directly from Google only after explicit SDK-terms consent. You can use an existing trusted `adb.exe` instead. [Distribution notes](docs/distribution-research.md).

## Build, contribute, and reproduce

See [CONTRIBUTING.md](CONTRIBUTING.md) for tool versions, build commands, tests, Android package variants, and signed-release automation. End users should download a release rather than build from source.

```powershell
powershell -NoProfile -ExecutionPolicy Bypass -File ./check.ps1
powershell -NoProfile -ExecutionPolicy Bypass -File ./build-desktop.ps1
```

Contributions and reproducible issue reports are welcome. Please provide synthetic diagnostics, not phone serial numbers, private keys, packet captures, or browsing data. [Report a bug](https://github.com/enesoglu/android-usb-reverse-tethering/issues/new/choose).

## Learn how reverse tethering works

The [reverse-tethering engineering guide](docs/reverse-tethering-engineering.md) explains USB link negotiation, ADB and accessory transports, Android TUN processing, authenticated packet sizing, encryption and flow control. It also separates documented Tetrd behavior from implementation details that are not public. Start with the [architecture](docs/architecture.md) if you want to work on USB Relay itself.

## Roadmap

1. Improve single-connection download speed and measure sustained upload and other phones.
2. Expand screen-off, long-duration, QUIC, Windows, and Android device testing.
3. Add trusted Windows code signing.
4. Evaluate AOA/WinUSB or a virtual-adapter transport through measurements, not assumed speed guarantees.
5. Improve multi-device USB selection and evaluate IPv6/ICMP with matching security tests.

## License

Copyright 2026 USB Relay contributors. **GNU GPL version 3 only (GPL-3.0-only)**; no warranty. Source and build instructions are provided alongside each binary release. Dependencies retain their own compatible licenses and notices; see [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md) and `third_party/`.

This is an independent implementation using gVisor netstack and Android VpnService. It is not affiliated with Google, Samsung, Genymobile/gnirehtet, or Tetrd, and does not include their commercial application engines.
