package relay

import (
	"context"
	"net"
	"net/netip"
	"sync/atomic"
	"time"
)

// HostAddressCache reports whether an address belongs to this PC. A background
// timer re-reads the interface list every interval, so adapters that come up
// during a session (VPN, WSL, Docker) are blocked within about one interval.
// Lookups never wait on a read: they cost one atomic load and one map read.
type HostAddressCache struct {
	lookup    func() ([]net.Addr, error)
	addresses atomic.Pointer[map[netip.Addr]bool]
}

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

// Contains reports whether address is currently assigned to a local interface.
func (c *HostAddressCache) Contains(address netip.Addr) bool {
	return (*c.addresses.Load())[address.Unmap()]
}

// reload replaces the address set. A failed read keeps the previous addresses.
func (c *HostAddressCache) reload() {
	addresses, err := c.lookup()
	if err != nil && c.addresses.Load() != nil {
		return
	}
	next := map[netip.Addr]bool{}
	for _, raw := range addresses {
		var ip net.IP
		switch value := raw.(type) {
		case *net.IPNet:
			ip = value.IP
		case *net.IPAddr:
			ip = value.IP
		}
		if address, ok := netip.AddrFromSlice(ip); ok {
			next[address.Unmap()] = true
		}
	}
	c.addresses.Store(&next)
}
