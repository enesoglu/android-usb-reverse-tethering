package relay

import (
	"net"
	"net/netip"
	"sync"
	"sync/atomic"
	"time"
)

// HostAddressCache reports whether an address belongs to this PC. It re-reads
// the interface list at most once per maxAge, so adapters that come up during a
// session (VPN, WSL, Docker) are blocked too. It is safe for concurrent use; a
// lookup with a fresh snapshot costs one atomic load and one map read.
type HostAddressCache struct {
	maxAge   time.Duration
	lookup   func() ([]net.Addr, error)
	snapshot atomic.Pointer[hostSnapshot]
	refresh  sync.Mutex
}

type hostSnapshot struct {
	addresses map[netip.Addr]bool
	read      time.Time
}

// NewHostAddressCache reads the PC's interface addresses now and refreshes them
// on demand when the last read is older than maxAge.
func NewHostAddressCache(maxAge time.Duration) *HostAddressCache {
	return newHostAddressCache(maxAge, net.InterfaceAddrs)
}

func newHostAddressCache(maxAge time.Duration, lookup func() ([]net.Addr, error)) *HostAddressCache {
	cache := &HostAddressCache{maxAge: maxAge, lookup: lookup}
	cache.reload(nil)
	return cache
}

// Contains reports whether address is currently assigned to a local interface.
func (c *HostAddressCache) Contains(address netip.Addr) bool {
	current := c.snapshot.Load()
	if time.Since(current.read) > c.maxAge && c.refresh.TryLock() {
		// Refresh in the background: the UDP forwarder calls this inline on
		// the phone's packet read loop, which must not wait for a slow
		// interface enumeration. Callers use the previous snapshot meanwhile.
		go func() {
			defer c.refresh.Unlock()
			if c.snapshot.Load() == current {
				c.reload(current)
			}
		}()
	}
	return current.addresses[address.Unmap()]
}

// reload replaces the snapshot. A failed read keeps the previous addresses.
func (c *HostAddressCache) reload(previous *hostSnapshot) {
	next := &hostSnapshot{addresses: map[netip.Addr]bool{}, read: time.Now()}
	if addresses, err := c.lookup(); err == nil {
		for _, raw := range addresses {
			var ip net.IP
			switch value := raw.(type) {
			case *net.IPNet:
				ip = value.IP
			case *net.IPAddr:
				ip = value.IP
			}
			if address, ok := netip.AddrFromSlice(ip); ok {
				next.addresses[address.Unmap()] = true
			}
		}
	} else if previous != nil {
		next.addresses = previous.addresses
	}
	c.snapshot.Store(next)
}
