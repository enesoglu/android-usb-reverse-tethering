# USB Relay architecture

This page describes the source on `main`. See [the changelog](../CHANGELOG.md) for changes in each public release.

## Packet path

Android applications -> Android VpnService IPv4 TUN -> URV2/URV3 framed packets in TLS 1.3 -> USB ADB reverse -> host gVisor netstack -> host TCP/UDP sockets -> PC Internet connection.

The relay uses host TCP/UDP sockets without installing a network adapter. Android protects the transport socket from its own VPN before connecting to loopback. Go and Android's TLS implementations provide the cryptography; the application does not implement TLS primitives.

TLS negotiates ALPN `usb-relay/2`, requires P-256 client identity and verifies pinned SHA-256 SPKI hashes. Initial enrollment accepts a client identity only for a manually initiated pending connection and commits it after the fresh 32-byte nonce has been verified. Subsequent connections require the saved phone pin. The phone verifies the desktop pin provisioned through authorized ADB. TLS 1.2, a wrong nonce and changed pins fail. Handshakes time out; no plaintext version negotiation is supported. Up to 16 connections authenticate concurrently. When all slots are taken, a new connection replaces the oldest one that has sent no data, or the oldest overall. The first verified phone wins and the others are closed.

The encrypted application hello is ASCII URV2 followed by the 32-byte nonce for older peers, preserving a 1500-byte packet limit. Updated peers provision a bounded MTU and send URV3, the same nonce, and a two-byte big-endian requested MTU (1500–9000). After authentication/enrollment the relay replies URV3 and the agreed MTU; Android validates the agreement before creating its TUN. Each IP packet uses a two-byte big-endian length and must fit the session MTU. ALPN and mutual TLS requirements remain unchanged; MTU negotiation occurs inside TLS. Zero length followed by byte 1 is an explicit user-disconnect control frame. Invalid sizes/header lengths terminate the session; structurally valid IPv6 frames are counted/discarded without interrupting IPv4. IPv6 Internet forwarding is not implemented.

The relay reuses an uplink read buffer and writes downlink packets from netstack views into a buffered TLS writer. On Android, one thread decrypts the tunnel into a bounded 512 KiB buffer and another writes the packets to the TUN. A full buffer pauses the reader, which passes backpressure to the relay. Android requests `TCP_QUICKACK` on the loopback transport when a tunnel read finds no buffered data. The session uses platform TCP defaults if descriptor duplication or the socket option fails. [Transport rationale](reverse-tethering-engineering.md#tcp-acknowledgments-on-the-android-transport-socket).

## Module boundaries

- `internal/private`: bounded state I/O and atomic replacement. Windows uses current-user DPAPI. Linux and macOS use owner-only files. The Windows daemon and each terminal command that uses the state directory lock it until they exit.
- `internal/identity`: persistent P-256 certificate/key and SPKI pin. A corrupt identity or missing identity beside existing pairing state fails closed rather than silently resetting trust.
- `internal/securetunnel`: TLS authentication, exact peer validation, ALPN and enrollment boundary.
- `internal/relay`: packet validation, gVisor TCP/UDP forwarding, destination policy, fair bounded queue and aggregate metrics.
- `internal/adb`: argument-based subprocesses, USB discovery, provisioning through stdin and exclusive mapping lease. Each session compares the installed base APK SHA-256 to the verified bundled file. A mismatch or unavailable hash requires installation, where Android enforces signing identity; matching a version string is never signature proof. It never invokes a host shell, overwrites existing mappings, force-stops packages or kills the shared ADB server.
- `internal/manager`: trusted devices, settings, one active session, cancellation and reconnect policy behind a small ADB Backend interface. Tests replace ADB but use real TLS clients.
- `cmd/usb-relayd`: parent-owned newline JSON stdio commands/snapshots. No TCP/HTTP management API. Parent EOF and shutdown cancel sessions.
- `cmd/usb-relay-cli`: foreground Linux and macOS entry point for device listing, reverse tethering, and saved pairings. It checks and stages the companion APK against the supplied SHA-256 before provisioning.
- `desktop/UsbRelay`: WPF presentation, optional HKCU startup, NotifyIcon tray lifecycle, single-instance events and a child-manager adapter. Companion hashes are embedded in the desktop assembly and checked before execution/install.
- `android/src`: shell-protected provisioning, public controls that ignore config extras, non-exportable Android Keystore client key and foreground VPN service.

Windows stores identity and settings as DPAPI blobs in LocalAppData. The terminal app stores them as owner-only files in the [per-user configuration directory](INSTALLATION-CLI.md). Android config lives in private SharedPreferences; private key material stays in Keystore. Public fingerprints may be displayed; nonces, packet contents and destinations are not logged. Startup is per-user sign-in, opt-in, and rolls back the prior registry command if saving preferences fails.

## Resource and network policy

One active phone; maximum 256 network flows, shared by TCP and UDP. At the limit, a new flow takes the slot of the flow that has been idle longest, and the relay closes the old flow. A pending connection attempt counts as idle from its start, so unresponsive hosts cannot hold every slot. The phone-facing TCP send buffer is fixed at 512 KiB with autotuning disabled, independently from the WAN-facing host socket. This applies backpressure before a large USB backlog accumulates. Global output queue: at most 1024 packets and 8 MiB, with 64 packet slots and 64 KiB reserved from TCP admission for UDP. TCP per-flow cap 768, UDP per-flow cap 64. TCP output applies cancellable backpressure when full rather than manufacturing packet loss; UDP remains bounded and may be dropped. Queue closure and session cancellation wake waiting writers; TCP queue-wait counts distinguish waiting from rejection. Round-robin scheduling prevents a ready bulk flow from monopolizing queued service. UDP packets queued over 100 ms are discarded and counted. This is not FQ-CoDel. TCP idle timeout is 10 minutes; UDP to port 53 (DNS) 10 seconds, other UDP 90 seconds, based on monotonic elapsed time and checked at about a third of the limit (at most every 10 seconds). Android sends each plain-DNS lookup from a new source port, so the short DNS timeout keeps lookups from filling the shared flow slots and evicting idle connections. Buffered transport writes batch up to 21 ready packets, bounded by a 32 KiB buffer, and flush before waiting. Android drains up to 32 already-readable TUN packets per uplink flush without a waiting timer. VPN workers use Android display thread priority (-4) to reduce scheduling starvation observed with phone radios disabled; this is ordinary thread scheduling, not realtime execution or an OS-wide setting. USB writes time out after 15 seconds. Without an active Wi-Fi or mobile network, Android caps app receive buffers at about 110 KB. The companion therefore offers the relay a window of up to 512 KiB per TCP connection, holds data beyond the app's real window, and passes it on as the app reads. It promises at most 16 MiB beyond the real windows across all connections, and upload ACKs do not wait behind held data. Closing a session closes host/netstack sockets and releases queued references.

The relay blocks loopback, unspecified, multicast, broadcast, link-local and the PC's discovered interface addresses. The relay refreshes the host interface list about once a second for new flows and keeps the previous list if a refresh fails. It refuses all new flows until the first lookup succeeds. RFC 1918 networks and RFC 6598 shared space (`100.64.0.0/10`, also used by Tailscale) require an explicit LAN preference. Windows DNS validation applies the same private-address classification. `10.0.2.2` is allowed only for exact diagnostic ports selected by the isolated lab daemon; the production desktop never supplies diagnostic ports. There is no general localhost bridge in the desktop.

## Lifecycle

The manager polls ADB once per second. Unknown phones need Trust & connect. A saved phone can reconnect with backoff 1/2/4/8/16 seconds; successful authentication resets backoff. The desktop provisions the companion through its content provider, which opens no activity on the phone. After provisioning, the phone has 30 seconds to complete authentication. A phone key mismatch suppresses retry after the peer proves possession of the session nonce. Manual desktop or phone stop suppresses the current attachment; new transport ID/detach or explicit Connect permits another attempt. Controller cleanup uses a distinct remote-stop action so it does not record user-stop suppression on Android. A force-stopped Android app requires user action. Android's VPN consent and OS restrictions still apply.

Each manager boot has a fresh attachment namespace, combined with ADB's transport ID. The manager acquires the reverse mapping with ADB's no-rebind option and removes it through the same transport ID as soon as the phone is verified; the established tunnel does not need it. The PC port stays bound until the mapping is gone, so another program cannot receive connections meant for the relay. A failed removal is retried, and tried again when the session ends. After an interrupted claim, the manager removes the mapping only if ADB lists its exact port pair. If the manager is killed before the phone is verified, the mapping stays until the phone is unplugged; ADB does not record which tool created a mapping, so a later session does not remove it. Stopping the companion and removing the mapping use the executable that created the lease. A saved ADB path applies to later discovery and new connection attempts. Closing to tray preserves the process; Exit shuts down the manager and mapping. A second desktop launch signals the existing process. A stopped daemon is reported rather than silently restarting a partially trusted session.

## Lab compatibility

`cmd/usb-relay` is the historical plaintext URV1 lab relay, now requires `--insecure-lab` and is excluded from the desktop bundle. Old raw benchmarks use the separate URT1 synthetic framing protocol and shell-protected BenchActivity. They are not the production VPN transport. Do not use `lab.connect` with the new companion; desktop commands replace it.

Only receiver-confirmed bytes and matching hashes establish goodput. USB link rate, raw ADB throughput, encrypted VPN goodput and public Internet speed remain separate measurements. See [verification scope](verification.md) for measured development builds.

## Primary references

- [Android VPN API and lockdown](https://developer.android.com/develop/connectivity/vpn)
- [Android Keystore](https://developer.android.com/privacy-and-security/keystore)
- [Windows DPAPI](https://learn.microsoft.com/en-us/windows/win32/api/dpapi/nf-dpapi-cryptprotectdata)
- [User sign-in startup registry](https://learn.microsoft.com/en-us/windows/win32/setupapi/run-and-runonce-registry-keys)
- [gVisor networking](https://gvisor.dev/docs/architecture_guide/networking/)
- [Gnirehtet technical design](https://github.com/Genymobile/gnirehtet/blob/master/DEVELOP.md)
- [Wintun userspace adapter API](https://www.wintun.net/)
- [Tetrd official listing](https://play.google.com/store/apps/details?id=com.robskie.tether)
- [Tetrd developer's historical accessory-mode explanation](https://www.reddit.com/r/androidapps/comments/elu1mo/tetrd_tethering_reverse_tethering_app_noroot/)

The Tetrd references do not disclose its complete current Windows routing implementation. They do not support a claim that it avoids all userspace processing or cannot suffer queue overflow.

## Actual-device compatibility findings

Windows native ADB reports `get-devpath` as `unknown` on this host. In that case the manager uses ADB's USB-only `-d get-serialno` selector and requires an exact match to the selected serial. Multiple USB devices make that fallback fail closed; this candidate supports one attached USB phone on this Windows backend. A network serial cannot satisfy the USB-only match.

Conscrypt signs an already-hashed TLS transcript through `NONEwithECDSA`. The Keystore generation policy therefore authorizes DIGEST_NONE plus SHA-256; TLS itself still hashes and uses TLS 1.3. The unusable pre-release alias is preserved and the corrected alias is `usb-relay-client-v2-tls`; desktop pins are never overwritten automatically. Protected diagnostics include a synthetic raw-digest signing/verification check. See [Android's TLS key guidance](https://developer.android.com/reference/android/security/keystore/KeyGenParameterSpec.Builder#setDigests(java.lang.String...)).

Shell cannot directly start a BIND_VPN_SERVICE-protected service. Provisioning and remote stop instead use `call` on the diagnostics provider, which checks the DUMP permission itself and requests a normal app-internal service start or stop. No activity opens, so this also works while another app is pinned; Android refuses new activities then. If the provider does not start the VPN, for example before VPN approval, the desktop opens the DUMP-protected provisioning activity. The transient provisioning activity also handles onNewIntent and ignores empty recreation intents without replacing private configuration.

A repeated real-device repro caught Android reusing the former provisioning task and delivering new configuration to its top SpeedActivity instead of ProvisionActivity (four of four failures). NEW_TASK|MULTIPLE_TASK fixed three of three minimized attempts. The controller uses those flags and gives provisioning no task affinity, history or recents entry. Main controls launch in their own task. On some phones, waiting for this activity with `am start -W` produced a warning or a timeout even though it handled the intent. The activity is now started without `-W`. The controller still rejects launch errors and uses the authentication deadline to detect a phone that never connects.
