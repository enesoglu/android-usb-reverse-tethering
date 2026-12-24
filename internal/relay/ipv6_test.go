package relay

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"net"
	"net/netip"
	"strings"
	"testing"
	"time"

	"gvisor.dev/gvisor/pkg/buffer"
	"gvisor.dev/gvisor/pkg/tcpip"
	"gvisor.dev/gvisor/pkg/tcpip/adapters/gonet"
	"gvisor.dev/gvisor/pkg/tcpip/network/ipv6"
	"gvisor.dev/gvisor/pkg/tcpip/stack"
)

func ipv6Address(text string, port uint16) tcpip.FullAddress {
	return tcpip.FullAddress{NIC: 1, Addr: tcpip.AddrFrom16(netip.MustParseAddr(text).As16()), Port: port}
}

func TestIPv6DestinationPolicy(t *testing.T) {
	site := netip.MustParsePrefix("2a00:1450:4001::/48")
	host := netip.MustParseAddr("2a00:1450:4001:1::5")
	for _, test := range []struct {
		name, address string
		want, wantLAN bool
	}{
		{"public", "2606:4700:4700::1111", true, true},
		{"public after IETF protocol range", "2001:200::1", true, true},
		{"public Google DNS", "2001:4860:4860::8888", true, true},
		{"device in the PC's site", "2a00:1450:4001:2::7", false, true},
		{"private", "fd00::7", false, true},
		{"private, unassigned half", "fc00::7", false, true},
		{"PC", host.String(), false, false},
		{"loopback", "::1", false, false},
		{"unspecified", "::", false, false},
		{"link-local", "fe80::7", false, false},
		{"former site-local", "fec0::7", false, false},
		{"link-local multicast", "ff02::1", false, false},
		{"global multicast", "ff0e::1", false, false},
		{"IPv4-compatible loopback", "::7f00:1", false, false},
		{"IPv4-translated", "::ffff:0:7f00:1", false, false},
		{"NAT64 loopback", "64:ff9b::7f00:1", false, false},
		{"NAT64 private network", "64:ff9b::c0a8:10a", false, false},
		{"local NAT64", "64:ff9b:1::1", false, false},
		{"6to4 private network", "2002:c0a8:10a::1", false, false},
		{"Teredo", "2001:0:c0a8:10a::1", false, false},
		{"discard-only", "100::1", false, false},
		{"documentation", "2001:db8::1", false, false},
		{"new documentation", "3fff::1", false, false},
		{"segment routing", "5f00::1", false, false},
		{"unassigned", "4000::1", false, false},
		{"diagnostic host", "fd3c:8f1e:62d7::1", false, false},
	} {
		address := netip.MustParseAddr(test.address)
		policy := Policy{IPv6: true, IsHostSite: site.Contains, IsHostAddress: func(a netip.Addr) bool { return a == host }}
		if got := policy.allow(address, 443); got != test.want {
			t.Errorf("%s: allowed %v, want %v", test.name, got, test.want)
		}
		policy.AllowLAN = true
		if got := policy.allow(address, 443); got != test.wantLAN {
			t.Errorf("%s with LAN: allowed %v, want %v", test.name, got, test.wantLAN)
		}
		policy.IPv6 = false
		if policy.allow(address, 443) {
			t.Errorf("%s: allowed while IPv6 is disabled", test.name)
		}
	}
	if (Policy{IPv6: true}).allow(netip.MustParseAddr("2606:4700:4700::1111"), 443) {
		t.Error("public address was allowed without knowing the PC's site")
	}
	diagnostic := Policy{IPv6: true, DiagnosticPorts: map[uint16]bool{12345: true}}
	if !diagnostic.allow(emulatorHost6, 12345) || diagnostic.allow(emulatorHost6, 12346) {
		t.Error("diagnostic access escaped its port allowlist")
	}
}

// FuzzIPv6DestinationPolicy checks that only ordinary public addresses pass
// without LAN access, and that LAN access adds only private and site addresses.
func FuzzIPv6DestinationPolicy(f *testing.F) {
	for _, seed := range []string{"2606:4700::1", "2001:db8::1", "2002:7f00:1::", "64:ff9b::7f00:1", "fd00::1", "fe80::1", "::ffff:127.0.0.1", "::1"} {
		address := netip.MustParseAddr(seed).As16()
		f.Add(address[:], uint8(0))
		f.Add(address[:], uint8(7))
	}
	f.Fuzz(func(t *testing.T, raw []byte, flags uint8) {
		address, ok := netip.AddrFromSlice(raw)
		if !ok || !address.Is6() || address.Is4In6() {
			t.Skip()
		}
		isHost, inSite, lan := flags&1 != 0, flags&2 != 0, flags&4 != 0
		policy := Policy{IPv6: true, AllowLAN: lan,
			IsHostAddress: func(netip.Addr) bool { return isHost },
			IsHostSite:    func(netip.Addr) bool { return inSite }}
		public := raw[0]&0xe0 == 0x20 && isInternetIPv6(address)
		private := raw[0]&0xfe == 0xfc && address != emulatorHost6
		want := !isHost && (public && (!inSite || lan) || private && lan)
		if got := policy.allow(address, 443); got != want {
			t.Fatalf("allow(%s) flags %03b = %v, want %v", address, flags, got, want)
		}
	})
}

// ipv6Packet builds a synthetic packet with the given next header and payload.
func ipv6Packet(source, target string, next byte, payload []byte) []byte {
	packet := make([]byte, 40, 40+len(payload))
	packet[0] = 0x60
	binary.BigEndian.PutUint16(packet[4:6], uint16(len(payload)))
	packet[6], packet[7] = next, 64
	from, to := netip.MustParseAddr(source).As16(), netip.MustParseAddr(target).As16()
	copy(packet[8:24], from[:])
	copy(packet[24:40], to[:])
	return append(packet, payload...)
}

func TestOnlyIPv6TCPAndUDPReachTheNetstack(t *testing.T) {
	const phone, remote = "fd3c:8f1e:62d7::2", "2606:4700:4700::1111"
	inner := func(next byte) []byte { return append([]byte{next}, make([]byte, 15)...) }
	for _, test := range []struct {
		name   string
		packet []byte
		want   bool
	}{
		{"TCP", ipv6Packet(phone, remote, 6, make([]byte, 20)), true},
		{"UDP", ipv6Packet(phone, remote, 17, make([]byte, 8)), true},
		{"UDP fragment", ipv6Packet(phone, remote, 44, inner(17)), true},
		{"TCP fragment", ipv6Packet(phone, remote, 44, inner(6)), true},
		{"ping", ipv6Packet(phone, remote, 58, make([]byte, 8)), false},
		{"router advertisement", ipv6Packet("fe80::1", "ff02::1", 58, make([]byte, 16)), false},
		{"ICMPv6 fragment", ipv6Packet(phone, remote, 44, inner(58)), false},
		{"truncated fragment header", ipv6Packet(phone, remote, 44, []byte{17}), false},
		{"nested fragment", ipv6Packet(phone, remote, 44, inner(44)), false},
		{"hop-by-hop options", ipv6Packet(phone, remote, 0, inner(17)), false},
		{"routing header", ipv6Packet(phone, remote, 43, inner(17)), false},
		{"destination options", ipv6Packet(phone, remote, 60, inner(17)), false},
		{"tunneled IPv4", ipv6Packet(phone, remote, 4, make([]byte, 20)), false},
		{"no payload", ipv6Packet(phone, remote, 59, nil), false},
		{"UDP multicast", ipv6Packet(phone, "ff02::fb", 17, make([]byte, 8)), false},
		{"IPv4-mapped target", ipv6Packet(phone, "::ffff:1.1.1.1", 6, make([]byte, 20)), false},
		{"IPv4-mapped source", ipv6Packet("::ffff:10.100.0.2", remote, 6, make([]byte, 20)), false},
	} {
		if got := forwardableIPv6(test.packet); got != test.want {
			t.Errorf("%s: forwarded %v, want %v", test.name, got, test.want)
		}
	}
}

func TestDestinationKeepsTheIPVersion(t *testing.T) {
	for _, test := range [][3]string{
		{"1.1.1.1:53", "udp4", "1.1.1.1:53"},
		{"10.0.2.2:80", "udp4", "127.0.0.1:80"},
		{"[2606:4700:4700::1111]:53", "udp6", "[2606:4700:4700::1111]:53"},
		{"[fd3c:8f1e:62d7::1]:80", "udp6", "[::1]:80"},
	} {
		if network, address := destination("udp", netip.MustParseAddrPort(test[0])); network != test[1] || address != test[2] {
			t.Errorf("%s: dialed %s %s", test[0], network, address)
		}
	}
}

func TestIPv6QueueKeys(t *testing.T) {
	packet := func(target string, next byte, extension []byte, port uint16) *stack.PacketBuffer {
		p := stack.NewPacketBuffer(stack.PacketBufferOptions{ReserveHeaderBytes: 60, Payload: buffer.MakeWithData([]byte{1})})
		if port != 0 {
			binary.BigEndian.PutUint16(p.TransportHeader().Push(8)[:2], port)
		}
		headers := ipv6Packet("2606:4700:4700::1111", target, next, extension)
		copy(p.NetworkHeader().Push(len(headers)), headers)
		return p
	}
	key := func(p *stack.PacketBuffer) (flowKey, bool) { defer p.DecRef(); return keyFor(p) }
	const phone = "fd3c:8f1e:62d7::2"
	first, udp := key(packet(phone, 17, nil, 1000))
	if !udp {
		t.Error("UDP packet was queued as TCP")
	}
	if same, _ := key(packet(phone, 17, nil, 1000)); same != first {
		t.Error("one flow has two keys")
	}
	if other, _ := key(packet(phone, 17, nil, 1001)); other == first {
		t.Error("ports are not part of the key")
	}
	if other, _ := key(packet("fd3c:8f1e:62d7::3", 17, nil, 1000)); other == first {
		t.Error("the full address is not part of the key")
	}
	if tcp, udp := key(packet(phone, 6, nil, 1000)); udp || tcp == first {
		t.Error("TCP packet was queued as UDP")
	}
	if _, udp := key(packet(phone, 44, []byte{17, 0, 0, 1, 0, 0, 0, 1}, 0)); !udp {
		t.Error("UDP fragment was queued as TCP")
	}
}

// listenIPv6 returns echo servers on the IPv6 loopback address.
func listenIPv6(t *testing.T) (tcpPort, udpPort uint16) {
	t.Helper()
	listener, err := net.Listen("tcp6", "[::1]:0")
	if err != nil {
		t.Skipf("no IPv6 loopback: %v", err)
	}
	t.Cleanup(func() { listener.Close() })
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go func() { defer conn.Close(); io.Copy(conn, conn) }()
		}
	}()
	server, err := net.ListenUDP("udp6", &net.UDPAddr{IP: net.IPv6loopback})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { server.Close() })
	if err := server.SetWriteBuffer(udpBufferSize); err != nil {
		t.Fatal(err)
	}
	go func() {
		data := make([]byte, udpBufferSize)
		for {
			n, address, err := server.ReadFrom(data)
			if err != nil {
				return
			}
			server.WriteTo(data[:n], address)
		}
	}()
	return uint16(listener.Addr().(*net.TCPAddr).Port), uint16(server.LocalAddr().(*net.UDPAddr).Port)
}

func TestIPv6RelayForwardsTCPAndUDP(t *testing.T) {
	tcpPort, udpPort := listenIPv6(t)
	s, metrics := testClientPolicy(t, true, Policy{IPv6: true, DiagnosticPorts: map[uint16]bool{tcpPort: true, udpPort: true}})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	conn, err := gonet.DialContextTCP(ctx, s, ipv6Address(emulatorHost6.String(), tcpPort), ipv6.ProtocolNumber)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(5 * time.Second))
	sent := bytes.Repeat([]byte("synthetic IPv6 "), 20000)
	go conn.Write(sent)
	got := make([]byte, len(sent))
	if _, err := io.ReadFull(conn, got); err != nil || !bytes.Equal(got, sent) {
		t.Fatalf("TCP echo changed: %v", err)
	}

	remote := ipv6Address(emulatorHost6.String(), udpPort)
	datagrams, err := gonet.DialUDP(s, nil, &remote, ipv6.ProtocolNumber)
	if err != nil {
		t.Fatal(err)
	}
	defer datagrams.Close()
	datagrams.SetDeadline(time.Now().Add(5 * time.Second))
	for _, size := range []int{1, 1200, 16000, 65507} { // the larger ones are fragmented
		sent := bytes.Repeat([]byte{7}, size)
		if _, err := datagrams.Write(sent); err != nil {
			t.Fatal(err)
		}
		got := make([]byte, udpBufferSize)
		if n, err := datagrams.Read(got); err != nil || !bytes.Equal(got[:n], sent) {
			t.Fatalf("%d-byte datagram changed: n=%d err=%v", size, n, err)
		}
	}
	if discarded := metrics.UnsupportedIPv6.Load(); discarded != 1 {
		t.Errorf("%d IPv6 packets were discarded, want only the control packet", discarded)
	}
}

// Apps fall back to IPv4 sooner when the relay refuses instead of staying silent.
func TestIPv6RelayRefusesDeniedTargetsQuickly(t *testing.T) {
	s, metrics := testClientPolicy(t, true, Policy{IPv6: true, AllowLAN: true})
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	for index, address := range []string{emulatorHost6.String(), "64:ff9b::7f00:1", "2002:7f00:1::1"} {
		conn, err := gonet.DialContextTCP(ctx, s, ipv6Address(address, 443), ipv6.ProtocolNumber)
		if err == nil {
			conn.Close()
			t.Fatalf("%s was reachable", address)
		}
		if !strings.Contains(err.Error(), "refused") {
			t.Errorf("%s: %v, want a refusal", address, err)
		}
		if rejected := metrics.FlowRejections.Load(); rejected != uint64(index+1) {
			t.Errorf("%s: %d policy rejections, want %d", address, rejected, index+1)
		}
	}
}

func TestIPv6IsDiscardedWhenNotOffered(t *testing.T) {
	tcpPort, _ := listenIPv6(t)
	s, metrics := testClientPolicy(t, true, Policy{AllowLAN: true, DiagnosticPorts: map[uint16]bool{tcpPort: true}})
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	if conn, err := gonet.DialContextTCP(ctx, s, ipv6Address(emulatorHost6.String(), tcpPort), ipv6.ProtocolNumber); err == nil {
		conn.Close()
		t.Fatal("IPv6 was forwarded without being offered")
	}
	if metrics.InPackets.Load() != 0 || metrics.UnsupportedIPv6.Load() < 2 {
		t.Error("IPv6 packet reached the netstack")
	}
}
