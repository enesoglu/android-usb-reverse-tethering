# Verification scope and current limitations

USB Relay is public alpha software. Automated checks cover the relay, Android framing, desktop lifecycle and release packaging. Device coverage is limited; behavior across other OEMs, ports, cables and Android power policies can differ.

## Covered behavior

- Authenticated TLS transport, pinned identities, nonce validation and protected pairing state.
- Legacy packet framing and negotiated larger packets, with bounds checked at both ends.
- TCP and UDP forwarding, packet fragmentation, destination policy and fair bounded queues.
- Cancellable TCP backpressure and cleanup of blocked writers.
- Reconnect policy, explicit disconnect, Android provisioning without a launch wait, ADB path reload, package integrity and ordinary-app access denial.
- Desktop build, tray/startup behavior, installation packaging and APK signing checks.

These checks support development; they are not an independent security audit or a guarantee for every device.

## Performance

Negotiated packet sizing, ready-packet batching and reduced relay buffer copies reduce per-packet overhead. The Android app decrypts the tunnel and writes VPN packets on separate threads. Throughput also depends on USB negotiation, ADB behavior, phone scheduling, concurrent traffic and the remote endpoint. A fast cable alone does not determine application throughput. Saturation can increase latency, and a fixed minimum rate is not guaranteed.

See the [engineering guide](reverse-tethering-engineering.md) for the reasoning behind these choices and the [architecture](architecture.md) for the current implementation. Raw measurement logs and device identifiers are not part of the public documentation or release artifacts.

### Android downlink threads (0.5.0-alpha.5)

Development builds with and without the separate decryption thread were compared in alternating VPN sessions on a Samsung Galaxy S23 Ultra with Android 17 and one Windows 11 PC. The USB link ran at SuperSpeed with ADB 37.0.0. The phone downloaded 192 MiB per run from an HTTP server on the PC, and rates use the byte counts and times reported by `curl` on the phone.

| Test | Before | After |
| --- | --- | --- |
| Four parallel downloads | 577–613 Mbps | 901–990 Mbps |
| One download | 533–572 Mbps | 619–677 Mbps |
| Median time to first byte during four downloads | 36.1 / 37.9 ms | 23.8 / 23.5 ms |

No dropped VPN packets were recorded. These runs lasted a few seconds and did not check payload hashes. The traffic never left the PC, so they do not measure internet speed. In a single Cloudflare sample per build, the phone reached 512 Mbps before and 630 Mbps after, while the PC reached 719–794 Mbps. Upload speed, long sessions, other phones and USB 2.0 links were not measured.

### PR #10 and #11 development build (before 0.5.0-alpha.3)

On one Windows-to-Android USB setup, fresh sessions before and after the benchmark passed local TCP, 100 UDP datagrams and public HTTPS. A trusted phone reconnected after restarting the manager. Changing the ADB path in a connected session took effect for discovery, and disconnect removed the original reverse mapping.

Three local 128 MiB synthetic downloads matched the Android receiver's SHA-256. Goodput was 199.5–209.4 Mbps, and concurrent UDP echo p95 was 18.7–21.2 ms with no loss in these runs. This sample describes one Windows host and one phone. Public Internet goodput, upload performance, broader device coverage, and the effect of each relay optimization need separate measurements.

## Remaining limits

- Windows x64 desktop and Linux or macOS terminal on x86-64 or ARM64. One active Android phone.
- IPv4 TCP/UDP; general IPv6 and ICMP forwarding are not implemented.
- One Android VPN per profile; some applications require a physical Wi-Fi/cellular transport.
- Screen-off, reboot, long-duration operation and OEM restrictions require broader coverage.
- Download consistency and latency under saturation remain development work.
- Windows binaries are not Authenticode-signed; independent auditing is pending.

Android may fall back to another network when the tunnel closes unless its Always-on VPN / Block connections without VPN policy is configured and verified. Read the [security model](security.md) before relying on that behavior.
