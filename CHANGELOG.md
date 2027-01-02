# Changelog

## Unreleased

- On Linux, `usb-relay-cli devices` shows phones that ADB reports as `no permissions` and prints a USB permissions hint instead of omitting them.
- On Linux and macOS, run `usb-relay-cli -version` to see the CLI version without ADB or a connected phone. Plain Go builds report `development`.
- List previously paired phones in the Linux and macOS terminal app with `usb-relay-cli paired`, even when no phone is connected.
- Optionally reach IPv6-only sites and services from the phone when the computer has a public IPv6 connection. Turn on **Allow IPv6** in the Windows settings or add `-ipv6` in the terminal app. It is off by default, which keeps the phone's VPN IPv4-only. Android still prefers IPv4 for hosts that support both, though an app can make its own choice. Local devices with public IPv6 addresses stay blocked unless LAN access is on.
- On Windows, see phones in the sidebar and use one screen to check the connection, view traffic rates, or change the internet source.
- On Android, see the connection state and what to do next on the main screen.
- Both apps follow the system’s light and dark themes. Windows has a new app icon, and Android has a new launcher icon.
- Windows settings save as you change them.
- Screen readers announce labeled phones and controls, connection status, and the selected internet source in Windows.
- Windows Narrator announces when a connection succeeds with either internet source.
- On Linux and macOS, `usb-relay-cli connect SERIAL` finds the companion APK and checksum next to the executable in an extracted release. Explicit overrides and development APKs still require both flags.
- Group terminal help options by the commands that use them, including the development state directory.
- Forget a disconnected phone that was left in phone sharing mode. It no longer resumes sharing or connects automatically when it returns.
- On Windows, prevent two sign-in sessions of the same user, for example over Remote Desktop, from running USB Relay on the same saved pairings. A second copy could keep trusting a forgotten phone and restore its pairing.
- Block all phone traffic until the PC's own addresses are known. If the first address lookup of a session failed, the phone could briefly reach services on the PC. The lookup is retried about once a second.
- Keep new connections and DNS lookups working when one phone app opens many connections or contacts unresponsive hosts. At the 256-flow limit, the relay now closes the flow that has been idle longest instead of refusing the new one.
- Pair and reconnect even when other connections occupy the tunnel port without identifying themselves. Up to 16 connections now authenticate at the same time, and the first verified phone closes the rest.
- On Android, speed up downloads that use few connections while the phone has no Wi-Fi or mobile network. Android then gives apps small receive buffers, which limited each connection to a fraction of the USB speed.
- Remove the ADB port mapping as soon as the phone is verified, so other phone apps cannot use it to reach the PC during a session. Failed removals are retried, and an interrupted connection attempt no longer leaves its mapping behind.
- On Windows, show live speed and the traffic chart while the computer uses the phone's internet. The numbers cover the phone's USB network adapter, so they stay near zero if Windows prefers another connection.
- Stay disconnected while ADB lists one phone serial on several transports, for example a phone reachable over USB and network ADB at the same time. The Windows relay used to start the first transport and then cancel the session on every device refresh; such a serial is now refused for manual and automatic connection until ADB lists it on one transport.
- Refuse a DNS server the relay would always block, such as `10.0.2.2`, which is reserved for diagnostic ports, even with LAN access on. The setting used to be saved while the phone's DNS traffic to it was refused, so no name resolved; the previous resolver stays saved.

## 0.5.0-alpha.6

- On Android, decrypt the tunnel and write VPN packets on separate threads. Phone downloads no longer stall on one thread waiting for a CPU core, which raises sustained download speed on fast USB links.

## 0.5.0-alpha.4

- Write the release checksum list with LF line endings, so `sha256sum -c SHA256SUMS.txt` works on Linux.
- List the connected phone first on the Connection and Your devices pages.
- On Windows, select the active phone on the Connection page when the app opens or another phone connects. A phone you pick yourself stays selected during reconnect attempts.

## 0.5.0-alpha.3

- Use the Android and Windows apps in Turkish. Both follow the system language and use English for any other language.
- On Android, see what to do next at each connection stage. The app supports larger text and uses larger, labeled touch targets.
- Connect and reconnect while another app is pinned to the phone screen. The companion is now started in the background instead of through an activity, which Android refused with an "unpin this app" message on every retry.
- On Windows, use a newly saved ADB path for device discovery and later connections without restarting. An existing session releases its mapping with the ADB executable that opened it.
- Require LAN access for carrier NAT addresses (`100.64.0.0/10`), including Tailscale destinations and DNS resolvers in that range. Refresh the PC's own addresses during sessions to block new flows to newly assigned interfaces.
- Release idle UDP DNS flow slots sooner. Reuse a relay read buffer, reduce downlink packet copies, and request quick TCP acknowledgments on Android before reading when no data is buffered.
- Start and stop the Android companion without waiting for the transient provisioning activity to draw, improving repeated connections on affected phones.
- Coordinate Windows daemon shutdown with command writes and distinguish Android force-stop from other connection errors.
- Build with Go 1.27.5, which fixes four standard library vulnerabilities.
- On Windows, use clearer connection and setup guidance, screen-reader labels, keyboard focus indicators, and Windows contrast themes.

## 0.5.0-alpha.2

- Add downloadable Linux and macOS terminal bundles for x86-64 and ARM64, with the signed Android companion and SHA-256 checksums.
- Add foreground sessions, saved phone identities, and USB reconnect on Linux and macOS.
- Add Windows controls for switching between the computer's and the phone's internet connections on compatible devices.
- Remember USB sharing separately for each phone. A previously used phone can resume sharing when it returns without blocking other phones.
- Harden tunnel startup, Android service shutdown and installer updates.
- Preserve large IPv4 UDP datagrams on macOS and validate both new platforms in CI.
- Make the VPN disconnect regression test wait for the phone to receive the tunnel response.

## 0.4.0-alpha.1

- Negotiate up to 9000-byte USB VPN packets inside authenticated TLS while retaining 1500-byte v2 compatibility.
- Batch already-ready Android uplink packets and prioritize VPN worker scheduling.
- Apply bounded, cancellable TCP queue backpressure with an 8 MiB byte budget and reserved UDP headroom.

- Add a separate start-minimized preference that opens directly in the system tray.
- Honor the saved window preference for Windows sign-in startup.

- Publish a reusable reverse-tethering engineering guide and simplify public documentation.
- Keep detailed device/session evidence local and use generic preview data.

## 0.3.0-alpha.1

First public alpha of USB Relay for Windows x64 and Android 10+.

- Per-user Windows installer and self-contained portable package.
- English computer-and-phone setup guide and offline help.
- Setup assistant with optional Google-hosted, hash-verified platform-tools download after terms consent.
- Separate public Android application ID and persistent project release signing.
- Native tray, optional sign-in startup, trusted-device reconnect, mutual TLS and protected local identities.
- CI checks, repeatable package builds, release checksums and corresponding source archive.

### Known limitations

VPN throughput remains below the raw ADB control. The measured default was approximately 128 Mbps for a hash-verified 512 MiB transfer with loaded UDP p95 around 20 ms. IPv6, ICMP, ARM64-native builds, broad OEM validation and Windows code signing are not part of this alpha. See the verification report for unverified cases.
