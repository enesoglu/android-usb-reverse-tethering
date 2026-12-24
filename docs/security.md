# Security model and release gates

## Scope and trust

Protect the USB data stream from unauthenticated local peers, prevent ordinary Android apps from redirecting the tunnel, prevent automatic trust of new or changed phone identities, and bound resource usage. The trusted computing base includes the host operating system and the logged-in user, Android and its Keystore, the Google ADB executable and its authorized host key, the bundled application binaries, Go TLS, Android TLS and gVisor.

Initial pairing is trust-on-first-use over an already-authorized ADB link to a physically selected USB phone. This does not defend against a compromised authorized computer or malicious replacement binaries. ADB grants broad device debugging access: enable it only for trusted computers. Keep remote/wireless debugging off when unused. The app refuses non-USB device paths for pairing.

The PC can observe traffic that is not independently end-to-end encrypted. This app does not replace application HTTPS, provide Internet anonymity or prevent an administrator/root attacker from controlling an endpoint. The Windows app uses user-scoped DPAPI. The Linux and macOS CLI keeps identity and pairing records as unencrypted files in an owner-only directory. Both models trust processes running as the same user. Keystore prevents exporting a key through its API but cannot make a compromised app incapable of requesting signatures. Hardware-backed storage is not asserted without device inspection.

## Implemented controls

| Boundary | Control | Evidence |
| --- | --- | --- |
| Tunnel endpoint | TLS 1.3, required client identity, exact saved SPKI, ALPN | Real host TLS positive and negative tests |
| First enrollment | Manual selection, fresh 256-bit nonce, persistence only after authentication | Wrong nonce and failed persistence tests |
| Persistent trust | Windows DPAPI or owner-only Linux and macOS storage, atomic files, no silent identity reset | Roundtrip, permission, and missing-key tests |
| Android configuration | DUMP-protected component, launcher ignores config extras | Ordinary-UID permission probe coverage on Android |
| Phone identity | P-256 non-exportable Android Keystore key | Actual Go/Android TLS and synthetic non-exportable-key signing passed |
| Executable discovery | Absolute ADB paths only; rejected current-directory/PATH ErrDot and relative SDK candidates | Search-path hijack regression test |
| Local management | Parent-owned stdio, no control network listener | Architecture and desktop lifecycle check |
| Network destinations | Deny PC-local and link-local addresses, and private LAN by default. IPv6 uses an allowlist and treats the PC's site as LAN | Destination policy tests and fuzzing; explicit diagnostic port allowlist |
| Congestion | Bounded per-flow/global queue, stale UDP drop, flow cap with longest-idle eviction, deadlines | Queue cap/fairness/staleness and full flow pool tests; sustained device load pending |
| Cleanup/reconnect | Scoped mapping lease, cancellation, stop suppression, key mismatch lockout | Manager tests plus actual cable detach/reconnect and application restart passed |
| Companion tampering | Embedded Windows hashes or an explicit CLI checksum verify the local APK. The installed APK hash is checked on every session, and changed APKs go through Android signature enforcement | Changed-file rejection, actual signed device update and exact-file comparison |
| Startup | Opt-in HKCU sign-in command with quoted path, rollback | Temporary registry-value self-test |

No traffic content, destination addresses, raw ADB output, tokens or private key material is included in normal diagnostics. UI device names/serials and public fingerprints are local pairing metadata. Reports use synthetic traffic. The nonce is not a Windows process argument; it travels over stdin into the authorized device shell and is necessarily accessible to that trusted shell.

## Operational limits

The relay forwards TCP and UDP over IPv4, and over IPv6 if the user allows it and the PC has a public IPv6 connection. IPv6 is off by default. By default, the relay blocks RFC 1918 private ranges and RFC 6598 shared addresses (`100.64.0.0/10`, used by carrier NAT and Tailscale). This includes DNS resolvers in those ranges. If an upgrade leaves a shared-range resolver blocked, choose a public IPv4 resolver or explicitly enable LAN access and reconnect. The relay checks the PC address list when admitting new flows and refreshes it about once a second during a session. A failed refresh keeps the last successful list. The PC addresses on that list stay blocked with LAN access enabled. Until the first lookup succeeds, the relay refuses all new flows.

Over IPv6, local devices usually have public addresses. The relay therefore treats the `/48` around each public PC address as LAN and blocks it by default, together with private `fc00::/7` addresses. It always blocks the well-known ranges that embed an IPv4 address, such as NAT64, 6to4 and Teredo. Two cases cannot be recognized from the PC's addresses: a local network that uses an unrelated public prefix, such as a second internet provider, and the router's own public address if it lies outside the site's `/48`. Their firewalls must protect them, as they do from the internet.

When allowed, IPv6 traffic uses the PC's own IPv6 connection. If a VPN on the PC covers only IPv4 and does not block IPv6, IPv6 traffic from the phone bypasses that VPN, as it does for programs on the PC.

Resource limits reduce risk but do not make authenticated traffic incapable of exhausting CPU or bandwidth. UDP loss under congestion is expected and counted.

When the tunnel stops, Android may return to Wi-Fi/mobile unless the user enables its OS Always-on/Block-without-VPN policy. Lockdown behavior, reboot/screen-off recovery and OEM background restrictions must be tested on the real phone before claiming strict fallback protection. Turning a preference on in the desktop cannot silently grant Android's VPN permission.

Development APKs use a local development signing key. Public APKs use a separate long-lived release key; its public certificate is committed, while the private key is stored outside the checkout and in restricted release-workflow secrets. Windows binaries are not Authenticode signed. Hashes inside an unsigned application are not a trusted software distribution/update system. No automatic updater, telemetry, certificate authority, administrator service or kernel/network driver is installed.

## Gates before a public stable release

1. Extend the passed actual-device mutual-TLS and permission probes with real changed-key, first-consent denial and certificate expiry cases.
2. Extend the passed cable detach/reattach, manager restart and desktop stop checks with actual phone stop, force-stop, revocation, reboot and screen-off cases.
3. Run receiver-hashed sustained TCP downloads alongside UDP/QUIC under load; record goodput, loss, latency, CPU and memory. The current [speed tests](verification.md#performance) are short. Repeat with sustained load and more devices before guaranteeing a speed.
4. Test Android lockdown/fallback and IPv6 forwarding on supported OS versions, including DNS routing and address preference.
5. Review the attack surface independently, establish supported OS versions, vulnerability reporting and dependency update procedures.
6. Maintain GPL-3.0-only corresponding-source distribution, protected release signing, dependency notices, and independently reviewable release provenance. Windows Authenticode signing remains pending.

No certification, independent audit, zero-copy, kernel-only forwarding, guaranteed gigabit or loss-free networking is claimed by this development candidate.
