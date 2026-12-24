package relay

import (
	"net"
	"net/netip"
)

// IPv6 next-header values.
const (
	ipv6TCP      = 6
	ipv6UDP      = 17
	ipv6Fragment = 44
)

// HostHasIPv6 reports whether the PC has a route to the IPv6 Internet from a
// public address. Connecting a UDP socket only selects the route; it sends no
// packet. The route can still be broken further away.
func HostHasIPv6() bool {
	conn, err := net.Dial("udp6", "[2606:4700:4700::1111]:53")
	if err != nil {
		return false
	}
	defer conn.Close()
	local, ok := conn.LocalAddr().(*net.UDPAddr)
	return ok && isInternetIPv6(local.AddrPort().Addr())
}

// forwardableIPv6 reports whether a packet that passed ReadPacket may enter the
// netstack. Only unicast TCP and UDP pass, fragmented or not. Everything else
// is Android's own control traffic, or would exercise netstack features that
// the relay does not need: ICMPv6, including router advertisements and pings
// that the netstack would answer in the name of the real host, and other
// extension headers.
func forwardableIPv6(packet []byte) bool {
	protocol := packet[6]
	if protocol == ipv6Fragment {
		if len(packet) < 48 {
			return false
		}
		protocol = packet[40]
	}
	if protocol != ipv6TCP && protocol != ipv6UDP {
		return false
	}
	source, _ := netip.AddrFromSlice(packet[8:24])
	target, _ := netip.AddrFromSlice(packet[24:40])
	return !source.Is4In6() && !target.Is4In6() && !target.IsMulticast()
}
