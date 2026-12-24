package relay

import (
	"context"
	"net"
	"net/netip"
	"slices"
	"sync/atomic"
	"time"
)

// HostAddressCache reports whether an address belongs to this PC or, for IPv6,
// to the site it is connected to. A background
// timer re-reads the interface list every interval, so adapters that come up
// during a session (VPN, WSL, Docker) are blocked within about one interval.
// Lookups never wait on a read: they cost one atomic load and one map read.
type HostAddressCache struct {
	lookup func() ([]net.Addr, error)
	// current is nil until a lookup has succeeded.
	current atomic.Pointer[hostNetworks]
}

type hostNetworks struct {
	addresses map[netip.Addr]bool
	sites     []netip.Prefix
}

// siteBits is the largest IPv6 allocation a home or office normally receives
// (RFC 6177). Its other networks, such as a guest or IoT network, share it.
const siteBits = 48

// NewHostAddressCache reads the PC's interface addresses now and again every
// interval until ctx ends.
func NewHostAddressCache(ctx context.Context, interval time.Duration) *HostAddressCache {
	return newHostAddressCache(ctx, interval, net.InterfaceAddrs)
}

func newHostAddressCache(ctx context.Context, interval time.Duration, lookup func() ([]net.Addr, error)) *HostAddressCache {
	cache := &HostAddressCache{lookup: lookup}
	cache.reload()
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				cache.reload()
			}
		}
	}()
	return cache
}

// Contains reports whether address must be treated as assigned to a local
// interface. Until a lookup has succeeded the PC's addresses are unknown, so it
// returns true for every address.
func (c *HostAddressCache) Contains(address netip.Addr) bool {
	current := c.current.Load()
	return current == nil || current.addresses[address.Unmap()]
}

// ContainsSite reports whether a public IPv6 address lies in the PC's own site.
// Devices on the local network usually have public IPv6 addresses, so their
// address alone does not show that they are local. Like Contains, it returns
// true for every address until a lookup has succeeded.
func (c *HostAddressCache) ContainsSite(address netip.Addr) bool {
	current := c.current.Load()
	if current == nil {
		return true
	}
	for _, site := range current.sites {
		if site.Contains(address) {
			return true
		}
	}
	return false
}

// reload replaces the address set. A failed read, or one without any usable
// address, keeps the previous state: a working PC always has a loopback address.
func (c *HostAddressCache) reload() {
	addresses, err := c.lookup()
	if err != nil {
		return
	}
	next := &hostNetworks{addresses: map[netip.Addr]bool{}}
	for _, raw := range addresses {
		var ip net.IP
		bits := siteBits
		switch value := raw.(type) {
		case *net.IPNet:
			ip = value.IP
			if ones, size := value.Mask.Size(); size == 128 {
				bits = min(bits, ones) // An even larger on-link network is local too.
			}
		case *net.IPAddr:
			ip = value.IP
		}
		address, ok := netip.AddrFromSlice(ip)
		if !ok {
			continue
		}
		address = address.Unmap()
		next.addresses[address] = true
		if isInternetIPv6(address) {
			site := netip.PrefixFrom(address, bits).Masked()
			if !slices.Contains(next.sites, site) {
				next.sites = append(next.sites, site)
			}
		}
	}
	if len(next.addresses) > 0 {
		c.current.Store(next)
	}
}
