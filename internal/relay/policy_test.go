package relay

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"sync"
	"testing"
	"time"
)

func TestDestinationPolicy(t *testing.T) {
	for _, entry := range []struct {
		ip   string
		lan  bool
		want bool
	}{{"1.1.1.1", false, true}, {"127.0.0.1", true, false}, {"169.254.169.254", true, false}, {"192.168.1.10", false, false}, {"192.168.1.10", true, true}, {"224.0.0.1", true, false}, {"10.0.2.2", true, false}, {"0.0.0.0", true, false}, {"100.100.1.1", false, false}, {"100.100.1.1", true, true}, {"100.63.255.255", false, true}, {"100.128.0.0", false, true}} {
		p := Policy{AllowLAN: entry.lan}
		if got := p.allow(netip.MustParseAddr(entry.ip), 443); got != entry.want {
			t.Errorf("%s lan=%v: %v", entry.ip, entry.lan, got)
		}
	}
	p := Policy{DiagnosticPorts: map[uint16]bool{12345: true}}
	if !p.allow(netip.MustParseAddr("10.0.2.2"), 12345) || p.allow(netip.MustParseAddr("10.0.2.2"), 12346) {
		t.Error("diagnostic access escaped port allowlist")
	}
}

func TestPolicyBlocksHostAddressesWithLAN(t *testing.T) {
	host := netip.MustParseAddr("192.168.1.5")
	p := Policy{AllowLAN: true, IsHostAddress: func(address netip.Addr) bool { return address == host }}
	if p.allow(host, 443) {
		t.Error("PC's own LAN address was allowed")
	}
	if p.allow(netip.MustParseAddr("::ffff:192.168.1.5"), 443) {
		t.Error("IPv4-mapped PC address was allowed")
	}
	if !p.allow(netip.MustParseAddr("192.168.1.6"), 443) {
		t.Error("other LAN address was refused")
	}
}

func TestHostAddressCacheRefreshes(t *testing.T) {
	var mu sync.Mutex
	current := []net.Addr{&net.IPNet{IP: net.ParseIP("192.168.1.5"), Mask: net.CIDRMask(24, 32)}}
	var lookupErr error
	lookups := 0
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cache := newHostAddressCache(ctx, time.Millisecond, func() ([]net.Addr, error) {
		mu.Lock()
		defer mu.Unlock()
		lookups++
		return current, lookupErr
	})
	set := func(addresses []net.Addr, err error) {
		mu.Lock()
		current, lookupErr = addresses, err
		before := lookups
		mu.Unlock()
		// Wait until the timer has read the new state at least twice.
		waitUntil(t, func() bool { mu.Lock(); defer mu.Unlock(); return lookups >= before+2 })
	}
	host, vpn := netip.MustParseAddr("192.168.1.5"), netip.MustParseAddr("100.101.102.103")
	if !cache.Contains(host) || cache.Contains(vpn) {
		t.Fatal("initial snapshot is wrong")
	}
	// A new adapter is seen without any lookup having to trigger a refresh.
	set([]net.Addr{&net.IPAddr{IP: net.ParseIP("100.101.102.103")}}, nil)
	if !cache.Contains(vpn) || cache.Contains(host) {
		t.Fatal("new adapter address was not picked up")
	}
	set(nil, errors.New("enumeration failed"))
	if !cache.Contains(vpn) {
		t.Fatal("failed refresh dropped known addresses")
	}
	// The timer stops with the session.
	cancel()
	time.Sleep(20 * time.Millisecond)
	mu.Lock()
	stopped := lookups
	mu.Unlock()
	time.Sleep(20 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	if lookups != stopped {
		t.Fatal("refresh kept running after the session ended")
	}
}

func waitUntil(t *testing.T, condition func() bool) {
	t.Helper()
	for deadline := time.Now().Add(2 * time.Second); !condition(); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("condition not reached")
		}
	}
}
