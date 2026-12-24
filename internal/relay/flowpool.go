package relay

import (
	"context"
	"sync"
	"sync/atomic"
	"time"
)

// maxFlows caps the slots that TCP and UDP flows of one session share.
const maxFlows = 256

// flowSlot tracks one flow's activity. The data path only touches this atomic;
// the pool lock is taken when a flow starts or ends, never per packet.
type flowSlot struct {
	origin time.Time
	last   atomic.Int64 // nanoseconds from origin to the latest activity
	cancel context.CancelFunc
}

func (s *flowSlot) touch()              { s.last.Store(int64(time.Since(s.origin))) }
func (s *flowSlot) idle() time.Duration { return time.Since(s.origin) - time.Duration(s.last.Load()) }

// flowPool admits every new flow. When it is full, it takes the slot of the flow
// that has been idle longest, so one app cannot block the rest of the phone.
type flowPool struct {
	mu      sync.Mutex
	origin  time.Time // shared by all slots, which makes their activity comparable
	limit   int
	slots   map[*flowSlot]struct{}
	metrics *Metrics
}

func newFlowPool(limit int, metrics *Metrics) *flowPool {
	return &flowPool{origin: time.Now(), limit: limit, slots: make(map[*flowSlot]struct{}, limit), metrics: metrics}
}

// acquire never waits for an evicted flow to finish, because UDP flows start on
// the packet-reading goroutine. Eviction cancels the flow's context, which aborts
// a pending dial or closes a bridged flow. A pending dial counts as idle since it
// started. The caller must release the slot.
func (p *flowPool) acquire(parent context.Context) (context.Context, *flowSlot) {
	ctx, cancel := context.WithCancel(parent)
	slot := &flowSlot{origin: p.origin, cancel: cancel}
	slot.touch()
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.slots) >= p.limit {
		var victim *flowSlot
		var oldest int64
		for candidate := range p.slots {
			if last := candidate.last.Load(); victim == nil || last < oldest {
				victim, oldest = candidate, last
			}
		}
		p.remove(victim)
		p.metrics.FlowEvictions.Add(1)
	}
	p.slots[slot] = struct{}{}
	p.metrics.ActiveFlows.Add(1)
	return ctx, slot
}

// release is a no-op for a flow that already lost its slot to eviction.
func (p *flowPool) release(slot *flowSlot) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.remove(slot)
}

func (p *flowPool) remove(slot *flowSlot) {
	if _, held := p.slots[slot]; !held {
		return
	}
	delete(p.slots, slot)
	slot.cancel()
	p.metrics.ActiveFlows.Add(-1)
}
