package relay

import (
	"net/netip"
	"testing"
)

// TestPolicyDocumentedInvariants pins the allow/deny contract for synthetic
// addresses; it performs no DNS lookup and opens no connection.
func TestPolicyDocumentedInvariants(t *testing.T) {
	for _, test := range []struct {
		name           string
		address        string
		port           uint16
		diagnosticPort uint16
		allowLAN       bool
		legacyLab      bool
		hostMatch      bool
		want           bool
	}{
		{"public unicast", "203.0.113.9", 443, 0, false, false, false, true},
		{"public unicast with LAN", "203.0.113.9", 443, 0, true, false, false, true},
		{"loopback", "127.0.0.1", 443, 0, true, false, false, false},
		{"IPv6 loopback", "::1", 443, 0, true, false, false, false},
		{"unspecified", "0.0.0.0", 443, 0, true, false, false, false},
		{"IPv6 unspecified", "::", 443, 0, true, false, false, false},
		{"multicast", "224.0.0.1", 443, 0, true, false, false, false},
		{"multicast discovery", "239.255.255.250", 443, 0, true, false, false, false},
		{"IPv6 multicast", "ff02::1", 443, 0, true, false, false, false},
		{"link-local metadata", "169.254.169.254", 443, 0, true, false, false, false},
		{"IPv6 link-local", "fe80::1", 443, 0, true, false, false, false},
		{"broadcast", "255.255.255.255", 443, 0, true, false, false, false},
		{"private network", "192.168.1.10", 443, 0, false, false, false, false},
		{"private network with LAN", "192.168.1.10", 443, 0, true, false, false, true},
		{"private network low range", "172.16.5.4", 443, 0, false, false, false, false},
		{"private network ten range", "10.1.2.3", 443, 0, false, false, false, false},
		{"shared address space", "100.64.0.1", 443, 0, false, false, false, false},
		{"shared address space with LAN", "100.100.1.1", 443, 0, true, false, false, true},
		{"below shared address space", "100.63.255.255", 443, 0, false, false, false, true},
		{"above shared address space", "100.128.0.0", 443, 0, false, false, false, true},
		{"emulator host", "10.0.2.2", 443, 0, true, false, false, false},
		{"emulator host diagnostic port", "10.0.2.2", 12345, 12345, true, false, false, true},
		{"emulator host other port", "10.0.2.2", 12346, 12345, true, false, false, false},
		{"PC host address with LAN", "192.168.1.5", 443, 0, true, false, true, false},
		{"legacy lab loopback", "127.0.0.1", 443, 0, false, true, false, true},
		{"legacy lab broadcast", "255.255.255.255", 443, 0, false, true, false, true},
		{"IPv4-mapped loopback", "::ffff:127.0.0.1", 443, 0, true, false, false, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			address := netip.MustParseAddr(test.address)
			policy := Policy{AllowLAN: test.allowLAN, LegacyLab: test.legacyLab}
			if test.diagnosticPort != 0 {
				policy.DiagnosticPorts = map[uint16]bool{test.diagnosticPort: true}
			}
			if test.hostMatch {
				policy.IsHostAddress = func(candidate netip.Addr) bool { return candidate == address }
			}
			if got := policy.allow(address, test.port); got != test.want {
				t.Fatalf("allow(%s, %d) = %v, want %v", test.address, test.port, got, test.want)
			}
		})
	}
}

// FuzzDestinationPolicy checks the documented destination rules with synthetic
// addresses. It calls Policy.allow directly and never dials or resolves a host.
func FuzzDestinationPolicy(f *testing.F) {
	for _, seed := range []struct {
		bits  uint32
		port  uint16
		flags uint8
	}{
		{0xcb007109, 443, 0},   // public unicast
		{0xc0a8010a, 443, 2},   // private network, LAN allowed
		{0x7f000001, 443, 3},   // loopback that also matches the PC's own address
		{0x0a000202, 12345, 4}, // emulator host with a diagnostic port
		{0xa9fea9fe, 443, 0},   // link-local
		{0x64400101, 443, 0},   // shared address space
		{0x00000000, 443, 0},   // unspecified
		{0xe0000001, 443, 0},   // multicast
		{0xffffffff, 443, 0},   // broadcast
		{0x7f000001, 443, 8},   // legacy lab overrides every denial
		{0xc0000201, 53, 1},    // public address that also matches the PC
		{0x64ffffff, 443, 2},   // shared address space boundary
	} {
		f.Add(seed.bits, seed.port, seed.flags)
	}
	f.Fuzz(func(t *testing.T, bits uint32, port uint16, flags uint8) {
		address := netip.AddrFrom4([4]byte{byte(bits >> 24), byte(bits >> 16), byte(bits >> 8), byte(bits)})
		policy := Policy{
			AllowLAN:        flags&2 != 0,
			LegacyLab:       flags&8 != 0,
			DiagnosticPorts: map[uint16]bool{port: flags&4 != 0},
			IsHostAddress:   func(candidate netip.Addr) bool { return flags&1 != 0 && candidate == address },
		}
		allowed := policy.allow(address, port)

		switch {
		case policy.LegacyLab:
			if !allowed {
				t.Fatalf("legacy lab denied %s, %d", address, port)
			}
		case address == emulatorHost:
			if allowed != (flags&4 != 0) {
				t.Fatalf("emulator host %s, %d allowed=%v without a diagnostic entry", address, port, allowed)
			}
		case address.IsLoopback() || address.IsUnspecified() || address.IsMulticast() || address.IsLinkLocalUnicast() || address == broadcast || flags&1 != 0:
			if allowed {
				t.Fatalf("PC-local or non-unicast destination %s, %d was allowed", address, port)
			}
		default:
			if want := !IsPrivate(address) || policy.AllowLAN; allowed != want {
				t.Fatalf("destination %s, %d allowed=%v, want %v", address, port, allowed, want)
			}
		}

		if policy.allow(address, port) != allowed {
			t.Fatalf("policy is not deterministic for %s, %d", address, port)
		}
		// Enabling LAN access and admitting one diagnostic port only widen the
		// policy, so an allowed destination stays allowed under both changes.
		wider := policy
		wider.AllowLAN = true
		wider.DiagnosticPorts = map[uint16]bool{port: true}
		if allowed && !wider.allow(address, port) {
			t.Fatalf("wider policy denied %s, %d", address, port)
		}
		// IPv4-mapped forms of the same address take the same decision.
		if mapped := netip.AddrFrom16(address.As16()); policy.allow(mapped, port) != allowed {
			t.Fatalf("mapped form of %s, %d decided differently", address, port)
		}
	})
}
