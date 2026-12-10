package relay

import (
	"net/netip"
)

var (
	emulatorHost = netip.MustParseAddr("10.0.2.2")
	broadcast    = netip.MustParseAddr("255.255.255.255")
	// sharedAddressSpace is RFC 6598 carrier-grade NAT space, also used by Tailscale.
	sharedAddressSpace = netip.MustParsePrefix("100.64.0.0/10")
)

// Policy denies PC-local services and private networks unless explicitly allowed.
// DiagnosticPorts is restricted to locally created test servers, never all loopback ports.
type Policy struct {
	AllowLAN        bool
	DiagnosticPorts map[uint16]bool
	// IsHostAddress reports the PC's own addresses, which stay blocked even
	// with AllowLAN. Use HostAddressCache.Contains outside tests.
	IsHostAddress func(netip.Addr) bool
	LegacyLab     bool
}

func (p Policy) allow(address netip.Addr, port uint16) bool {
	if p.LegacyLab {
		return true
	}
	address = address.Unmap()
	if address == emulatorHost {
		return p.DiagnosticPorts[port]
	}
	if address.IsLoopback() || address.IsUnspecified() || address.IsMulticast() || address.IsLinkLocalUnicast() || (p.IsHostAddress != nil && p.IsHostAddress(address)) || address == broadcast {
		return false
	}
	return !IsPrivate(address) || p.AllowLAN
}

// IsPrivate reports addresses that need the Allow LAN preference: RFC 1918
// private ranges and RFC 6598 shared address space (carrier NAT, Tailscale).
func IsPrivate(address netip.Addr) bool {
	address = address.Unmap()
	return address.IsPrivate() || sharedAddressSpace.Contains(address)
}
