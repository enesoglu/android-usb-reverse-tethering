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
	dns := Policy{AllowLAN: true}
	if dns.AllowsDNS(netip.MustParseAddr("10.0.2.2")) || dns.AllowsDNS(netip.MustParseAddr("255.255.255.255")) || dns.AllowsDNS(netip.Addr{}) || !dns.AllowsDNS(netip.MustParseAddr("1.1.1.1")) {
		t.Error("DNS validation did not follow the relay's destination rules")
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

func TestHostAddressCacheFindsIPv6Sites(t *testing.T) {
	network := func(text string) net.Addr {
		ip, subnet, err := net.ParseCIDR(text)
		if err != nil {
			t.Fatal(err)
		}
		return &net.IPNet{IP: ip, Mask: subnet.Mask}
	}
	addresses, lookupErr := []net.Addr(nil), errors.New("enumeration failed")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cache := newHostAddressCache(ctx, time.Hour, func() ([]net.Addr, error) { return addresses, lookupErr })
	internet := netip.MustParseAddr("2a02:db80::1")
	if !cache.ContainsSite(internet) {
		t.Fatal("address was treated as public before the PC's addresses were known")
	}
	addresses, lookupErr = []net.Addr{
		network("192.168.1.5/24"), network("fe80::5/64"), network("::1/128"), network("fd00::5/64"),
		network("2a00:1450:4001:1::5/64"), network("2a00:1450:4001:1::6/128"), // stable and temporary
		&net.IPAddr{IP: net.ParseIP("2a01:4f8:1:2::5")}, // no mask
		network("2600:1f00::5/40"),                      // larger on-link network
	}, nil
	cache.reload()
	for text, want := range map[string]bool{
		"2a00:1450:4001:1::9":  true,  // same network
		"2a00:1450:4001:ff::9": true,  // another network of the same site
		"2a00:1450:4002::9":    false, // next site
		"2a01:4f8:1:ffff::9":   true,
		"2a01:4f8:2::9":        false,
		"2600:1f00:ff::9":      true,
		"2600:1f00:100::9":     false,
		"2a02:db80::1":         false,
	} {
		if got := cache.ContainsSite(netip.MustParseAddr(text)); got != want {
			t.Errorf("ContainsSite(%s) = %v, want %v", text, got, want)
		}
	}
	if !cache.Contains(netip.MustParseAddr("2a00:1450:4001:1::6")) {
		t.Error("the PC's temporary address is unknown")
	}
	addresses, lookupErr = nil, errors.New("enumeration failed")
	cache.reload()
	if !cache.ContainsSite(netip.MustParseAddr("2a00:1450:4001:1::9")) || cache.ContainsSite(internet) {
		t.Error("failed refresh dropped the known sites")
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

func TestHostAddressCacheBlocksUntilFirstLookupSucceeds(t *testing.T) {
	host, internet := netip.MustParseAddr("192.168.1.5"), netip.MustParseAddr("1.1.1.1")
	for _, entry := range []struct {
		name      string
		addresses []net.Addr
		err       error
	}{
		{"error", nil, errors.New("enumeration failed")},
		{"error with partial list", []net.Addr{&net.IPAddr{IP: net.ParseIP("127.0.0.1")}}, errors.New("enumeration failed")},
		{"empty list", nil, nil},
		{"unusable list", []net.Addr{&net.TCPAddr{IP: net.ParseIP("192.168.1.5")}, &net.IPNet{}}, nil},
	} {
		t.Run(entry.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			addresses, lookupErr := entry.addresses, entry.err
			// The timer never fires here, so the test drives each reload.
			cache := newHostAddressCache(ctx, time.Hour, func() ([]net.Addr, error) { return addresses, lookupErr })
			policy := Policy{AllowLAN: true, IsHostAddress: cache.Contains}
			if policy.allow(host, 443) || policy.allow(internet, 443) {
				t.Fatal("destination was allowed before the PC's addresses were known")
			}
			addresses, lookupErr = []net.Addr{&net.IPNet{IP: net.ParseIP("192.168.1.5"), Mask: net.CIDRMask(24, 32)}}, nil
			cache.reload()
			if policy.allow(host, 443) || !policy.allow(internet, 443) {
				t.Fatal("successful lookup did not restore normal filtering")
			}
			addresses, lookupErr = entry.addresses, entry.err
			cache.reload()
			if policy.allow(host, 443) || !policy.allow(internet, 443) {
				t.Fatal("failed lookup replaced the last known addresses")
			}
		})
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
