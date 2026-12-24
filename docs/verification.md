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

### Internet speed

In Ookla Speedtest runs on a gigabit internet connection, a phone using USB Relay reached more than 900 Mbps in both download and upload. The computer providing the connection measured about 900 Mbps for download on the same line.

The internet connection was the limit in these tests, so they do not establish the highest speed USB Relay can reach:

- Local transfers through the complete encrypted tunnel, which do not use the internet connection, reached up to 990 Mbps with several parallel downloads.
- The USB transport alone, without the VPN and encryption, carried more than 1.2 Gbps on one connection and more than 2.5 Gbps on several.

Speeds above one gigabit may therefore be possible with further work on the app. This is an estimate, not a measured or promised result, and faster internet connections have not been tested.

### Effect of separate Android threads (0.5.0-alpha.6)

In local before-and-after tests, moving decryption to its own thread raised parallel downloads from about 600 Mbps to 900–990 Mbps. Median response time during those downloads fell from about 37 ms to 24 ms. These were short development-build transfers on one setup using a SuperSpeed USB link. They did not check payload hashes.

### Optional IPv6 (development build after 0.5.0-alpha.6)

On one Windows-to-Android USB setup, requests from the phone's shell gave these results:

- With IPv6 allowed, IPv6-only websites and HTTPS over IPv6 worked. Android's resolver, `Socket` and `HttpURLConnection` chose IPv4 for sites that support both; curl chose IPv6.
- With IPv6 off, the phone had no IPv6 address in the tunnel, IPv6 requests failed at once, and all tested sites used IPv4.
- The PC's public IPv6 addresses stayed blocked even with LAN access on, as did NAT64 and 6to4 forms of its loopback address. A test server on the PC was reachable at those public addresses from the PC itself. With LAN access off, another address in the PC's site was refused.
- A companion without IPv6 support connected normally while the PC allowed IPv6, and passed the IPv4 TCP, UDP and HTTPS checks.

Large UDP datagrams over IPv6 are covered only by automated tests with a simulated phone.

### PR #10 and #11 development build (before 0.5.0-alpha.3)

On one Windows-to-Android USB setup, fresh sessions before and after the benchmark passed local TCP, 100 UDP datagrams and public HTTPS. A trusted phone reconnected after restarting the manager. Changing the ADB path in a connected session took effect for discovery, and disconnect removed the original reverse mapping.

Three local 128 MiB synthetic downloads matched the Android receiver's SHA-256. Goodput was 199.5–209.4 Mbps, and concurrent UDP echo p95 was 18.7–21.2 ms with no loss in these runs. This sample describes one Windows host and one phone. Public Internet goodput, upload performance, broader device coverage, and the effect of each relay optimization need separate measurements.

## Remaining limits

- Windows x64 desktop and Linux or macOS terminal on x86-64 or ARM64. One active Android phone.
- TCP/UDP over IPv4 and optional IPv6. IPv6 is off by default and was tested on [one physical phone](#optional-ipv6-development-build-after-050-alpha6). ICMP forwarding is not implemented.
- One Android VPN per profile; some applications require a physical Wi-Fi/cellular transport.
- Screen-off, reboot, long-duration operation and OEM restrictions require broader coverage.
- Download consistency and latency under saturation remain development work.
- Windows binaries are not Authenticode-signed; independent auditing is pending.

Android may fall back to another network when the tunnel closes unless its Always-on VPN / Block connections without VPN policy is configured and verified. Read the [security model](security.md) before relying on that behavior.
