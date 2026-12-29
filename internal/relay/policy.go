package relay

import (
	"net/netip"
)

var (
	emulatorHost = netip.MustParseAddr("10.0.2.2")
	broadcast    = netip.MustParseAddr("255.255.255.255")
	// sharedAddressSpace is RFC 6598 carrier-grade NAT space, also used by Tailscale.
	sharedAddressSpace = netip.MustParsePrefix("100.64.0.0/10")

	// emulatorHost6 is the IPv6 counterpart of emulatorHost. It lies in the
	// private network of the phone's own tunnel address.
	emulatorHost6 = netip.MustParseAddr("fd3c:8f1e:62d7::1")
	// internetIPv6 is the only range assigned for global unicast (RFC 4291).
	internetIPv6 = netip.MustParsePrefix("2000::/3")
	// specialIPv6 lists parts of internetIPv6 that are not ordinary Internet
	// hosts. Teredo and 6to4 embed an IPv4 address, which could lead back to
	// the PC or its private network without passing the IPv4 rules.
	specialIPv6 = []netip.Prefix{
		netip.MustParsePrefix("2001::/23"),     // IETF protocols, including Teredo
		netip.MustParsePrefix("2001:db8::/32"), // documentation
		netip.MustParsePrefix("2002::/16"),     // 6to4
		netip.MustParsePrefix("3fff::/20"),     // documentation
	}
)

// Policy denies PC-local services and private networks unless explicitly allowed.
// DiagnosticPorts is restricted to locally created test servers, never all loopback ports.
type Policy struct {
	AllowLAN        bool
	DiagnosticPorts map[uint16]bool
	// IsHostAddress reports the PC's own addresses, which stay blocked even
	// with AllowLAN. Use HostAddressCache.Contains outside tests.
	IsHostAddress func(netip.Addr) bool
	// IPv6 enables IPv6 forwarding. Without it, the relay discards IPv6 packets.
	IPv6 bool
	// IsHostSite reports public IPv6 addresses of the PC's own site, which need
	// AllowLAN. If it is nil, every public IPv6 address needs AllowLAN. Use
	// HostAddressCache.ContainsSite outside tests.
	IsHostSite func(netip.Addr) bool
	LegacyLab  bool
}

func (p Policy) allow(address netip.Addr, port uint16) bool {
	if p.LegacyLab {
		return true
	}
	if !address.IsValid() {
		return false // An invalid address is never a relay destination.
	}
	address = address.Unmap()
	if address == emulatorHost || (p.IPv6 && address == emulatorHost6) {
		return p.DiagnosticPorts[port]
	}
	if address.IsLoopback() || address.IsUnspecified() || address.IsMulticast() || address.IsLinkLocalUnicast() || (p.IsHostAddress != nil && p.IsHostAddress(address)) || address == broadcast {
		return false
	}
	if address.Is6() {
		if !p.IPv6 {
			return false
		}
		if !address.IsPrivate() {
			if !isInternetIPv6(address) {
				return false
			}
			return p.AllowLAN || (p.IsHostSite != nil && !p.IsHostSite(address))
		}
	}
	return !IsPrivate(address) || p.AllowLAN
}

// AllowsDNS reports whether the relay would forward the phone's DNS traffic to
// address. The phone contacts its resolver on TCP and UDP port 53, so the
// relay's destination rules for that port decide whether the setting works.
func (p Policy) AllowsDNS(address netip.Addr) bool {
	return p.allow(address, 53)
}

// isInternetIPv6 reports ordinary public IPv6 addresses. It is an allowlist, so
// ranges that embed IPv4 addresses, such as NAT64, are excluded by default.
func isInternetIPv6(address netip.Addr) bool {
	if !internetIPv6.Contains(address) {
		return false
	}
	for _, special := range specialIPv6 {
		if special.Contains(address) {
			return false
		}
	}
	return true
}

// IsPrivate reports addresses that need the Allow LAN preference: RFC 1918
// and RFC 4193 private ranges and RFC 6598 shared address space (carrier NAT,
// Tailscale). Public IPv6 addresses on the local network need Policy.IsHostSite.
func IsPrivate(address netip.Addr) bool {
	address = address.Unmap()
	return address.IsPrivate() || sharedAddressSpace.Contains(address)
}
