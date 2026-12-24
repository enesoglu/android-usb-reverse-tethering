// Package relay terminates a USB-only packet tunnel in a userspace TCP/IP stack.
package relay

import (
	"bufio"
	"context"
	"crypto/subtle"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"runtime"
	"sync/atomic"
	"time"

	"gvisor.dev/gvisor/pkg/buffer"
	"gvisor.dev/gvisor/pkg/tcpip"
	"gvisor.dev/gvisor/pkg/tcpip/adapters/gonet"
	"gvisor.dev/gvisor/pkg/tcpip/header"
	"gvisor.dev/gvisor/pkg/tcpip/link/channel"
	"gvisor.dev/gvisor/pkg/tcpip/network/ipv4"
	"gvisor.dev/gvisor/pkg/tcpip/network/ipv6"
	"gvisor.dev/gvisor/pkg/tcpip/stack"
	"gvisor.dev/gvisor/pkg/tcpip/transport/tcp"
	"gvisor.dev/gvisor/pkg/tcpip/transport/udp"
	"gvisor.dev/gvisor/pkg/waiter"
)

// MTU is the largest negotiated packet; v2 clients retain their 1500-byte limit.
const MTU = 9000
const legacyMTU = 1500
const udpBufferSize = 65535
const Magic = "URV1"

// ErrPeerDisconnected marks an explicit user stop, which must suppress auto-reconnect.
var ErrPeerDisconnected = errors.New("phone requested disconnect")

// Metrics contains aggregate counts only; no addresses or traffic are logged.
type Metrics struct {
	TCPQueueWaits    atomic.Uint64
	TransportFlushes atomic.Uint64
	UDPQueueDrops    atomic.Uint64
	QueuedPackets    atomic.Int64
	UnsupportedIPv6  atomic.Uint64 // IPv6 packets discarded before the netstack
	InPackets        atomic.Uint64
	OutPackets       atomic.Uint64
	InBytes          atomic.Uint64
	OutBytes         atomic.Uint64
	QueueRejections  atomic.Uint64
	FlowRejections   atomic.Uint64 // refused by the destination policy
	FlowEvictions    atomic.Uint64 // closed to make room for a new flow
	DialFailures     atomic.Uint64
	ActiveFlows      atomic.Int64
}

type endpoint struct {
	ctx context.Context
	*channel.Endpoint
	metrics *Metrics
	queue   *fairQueue
}

// InvalidPacketError exposes header sizes without recording addresses or payload.
type InvalidPacketError struct {
	Version        int
	HeaderLength   int
	DeclaredLength int
	ReceivedLength int
}

func (e *InvalidPacketError) Error() string { return "invalid ipv4 packet" }

// ReadPacket rejects malformed framing and inconsistent IPv4 lengths.
func ReadPacket(reader io.Reader) ([]byte, error) { return readPacket(reader, MTU) }

func readPacket(reader io.Reader, limit int) ([]byte, error) {
	return readPacketInto(reader, nil, limit)
}

// readPacketInto reads one packet into scratch when it is large enough, so the
// serve loop can reuse one buffer. The result aliases scratch until the next call.
func readPacketInto(reader io.Reader, scratch []byte, limit int) ([]byte, error) {
	var prefix [2]byte
	if _, err := io.ReadFull(reader, prefix[:]); err != nil {
		return nil, err
	}
	size := int(binary.BigEndian.Uint16(prefix[:]))
	if size == 0 {
		var control [1]byte
		if _, err := io.ReadFull(reader, control[:]); err != nil {
			return nil, err
		}
		if control[0] == 1 {
			return nil, ErrPeerDisconnected
		}
		return nil, errors.New("unsupported control frame")
	}
	if size < 20 || size > limit {
		return nil, errors.New("invalid packet size")
	}
	if cap(scratch) < size {
		scratch = make([]byte, size)
	}
	packet := scratch[:size]
	if _, err := io.ReadFull(reader, packet); err != nil {
		return nil, err
	}
	version := int(packet[0] >> 4)
	ihl := int(packet[0]&15) * 4
	declared := int(binary.BigEndian.Uint16(packet[2:4]))
	valid := version == 4 && ihl >= 20 && ihl <= size && declared == size
	if version == 6 && size >= 40 {
		ihl = 40
		declared = 40 + int(binary.BigEndian.Uint16(packet[4:6]))
		valid = declared == size
	}
	if !valid {
		return nil, &InvalidPacketError{Version: version, HeaderLength: ihl, DeclaredLength: declared, ReceivedLength: size}
	}

	return packet, nil
}

// PacketWriter reuses one frame buffer and performs one transport write per packet.
// A PacketWriter belongs to a single writer goroutine.
type PacketWriter struct {
	writer io.Writer
	frame  [MTU + 2]byte
}

// NewPacketWriter creates a bounded packet encoder.
func NewPacketWriter(writer io.Writer) *PacketWriter { return &PacketWriter{writer: writer} }

// Write encodes one packet and handles partial transport writes.
func (writer *PacketWriter) Write(packet []byte) error {
	if len(packet) < 20 || len(packet) > MTU {
		return errors.New("invalid packet size")
	}
	binary.BigEndian.PutUint16(writer.frame[:2], uint16(len(packet)))
	copy(writer.frame[2:], packet)
	data := writer.frame[:len(packet)+2]
	for len(data) > 0 {
		n, err := writer.writer.Write(data)
		if err != nil {
			return err
		}
		if n == 0 {
			return io.ErrShortWrite
		}
		data = data[n:]
	}
	return nil
}

// WritePacket encodes one packet for callers without a persistent writer.
func WritePacket(writer io.Writer, packet []byte) error { return NewPacketWriter(writer).Write(packet) }

// writePacketBuffer frames a netstack packet straight from its backing views
// into writer, without first copying it into a contiguous slice.
func writePacketBuffer(writer *bufio.Writer, packet *stack.PacketBuffer) (int, error) {
	size := packet.Size()
	if size < 20 || size > MTU {
		return 0, errors.New("invalid packet size")
	}
	var prefix [2]byte
	binary.BigEndian.PutUint16(prefix[:], uint16(size))
	if _, err := writer.Write(prefix[:]); err != nil {
		return 0, err
	}
	// AsViewList avoids the per-packet slice allocation of AsSlices.
	views, offset := packet.AsViewList()
	remaining := size
	for view := views.Front(); view != nil && remaining > 0; view = view.Next() {
		data := view.AsSlice()
		if offset >= len(data) {
			offset -= len(data)
			continue
		}
		data = data[offset:]
		offset = 0
		if len(data) > remaining {
			data = data[:remaining]
		}
		if _, err := writer.Write(data); err != nil {
			return 0, err
		}
		remaining -= len(data)
	}
	if remaining != 0 {
		return 0, errors.New("packet buffer shorter than its size")
	}
	return size, nil
}

// target returns the address that a phone flow wants to reach.
func target(id stack.TransportEndpointID) netip.AddrPort {
	address, _ := netip.AddrFromSlice(id.LocalAddress.AsSlice())
	return netip.AddrPortFrom(address, id.LocalPort)
}

// destination returns the host socket network and address for an allowed target.
// The network fixes the IP version, so a flow is dialed as the policy saw it.
func destination(transport string, target netip.AddrPort) (string, string) {
	address := target.Addr()
	switch address {
	case emulatorHost:
		address = netip.AddrFrom4([4]byte{127, 0, 0, 1})
	case emulatorHost6:
		address = netip.IPv6Loopback()
	}
	version := "4"
	if address.Is6() {
		version = "6"
	}
	return transport + version, netip.AddrPortFrom(address, target.Port()).String()
}

// Serve handles one authenticated tunnel and releases all flows when it ends.
func Serve(parent context.Context, conn net.Conn, token []byte, metrics *Metrics) error {
	return serve(parent, conn, token, metrics, Policy{LegacyLab: true}, nil, Magic)
}

// ServeWithPolicy accepts authenticated v2/v3 framing; MTU negotiation stays inside TLS.
func ServeWithPolicy(parent context.Context, conn net.Conn, nonce []byte, metrics *Metrics, policy Policy, authenticated func() error) error {
	return serve(parent, conn, nonce, metrics, policy, authenticated, "URV2")
}
func serve(parent context.Context, conn net.Conn, token []byte, metrics *Metrics, policy Policy, authenticated func() error, magic string) error {
	if len(token) != 32 {
		return errors.New("token must contain 32 bytes")
	}
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	defer conn.Close()
	stopClose := context.AfterFunc(ctx, func() { conn.Close() })
	defer stopClose()
	conn.SetDeadline(time.Now().Add(5 * time.Second))
	var hello [36]byte
	if _, err := io.ReadFull(conn, hello[:]); err != nil {
		return fmt.Errorf("read handshake: %w", err)
	}
	negotiated := magic == "URV2" && string(hello[:4]) == "URV3"
	if (!negotiated && string(hello[:4]) != magic) || subtle.ConstantTimeCompare(hello[4:], token) != 1 {
		return errors.New("unauthorized tunnel")
	}
	mtu := legacyMTU
	if magic == Magic {
		mtu = MTU
	} // isolated legacy-lab protocol
	if negotiated {
		var requested [2]byte
		if _, err := io.ReadFull(conn, requested[:]); err != nil {
			return err
		}
		mtu = int(binary.BigEndian.Uint16(requested[:]))
		if mtu < legacyMTU || mtu > MTU {
			return errors.New("invalid negotiated MTU")
		}
		magic = "URV3"
	}
	if authenticated != nil {
		if err := authenticated(); err != nil {
			return err
		}
	}
	if _, err := io.WriteString(conn, magic); err != nil {
		return err
	}
	if negotiated {
		var agreed [2]byte
		binary.BigEndian.PutUint16(agreed[:], uint16(mtu))
		if _, err := conn.Write(agreed[:]); err != nil {
			return err
		}
	}
	conn.SetDeadline(time.Time{})
	link := &endpoint{ctx: ctx, Endpoint: channel.New(1, uint32(mtu), ""), metrics: metrics, queue: newFairQueue(metrics)}
	defer link.queue.close()
	networks := []stack.NetworkProtocolFactory{ipv4.NewProtocol}
	routes := []tcpip.Route{{Destination: header.IPv4EmptySubnet, NIC: 1}}
	if policy.IPv6 {
		// Zero options leave router advertisements, address generation and
		// multicast reports disabled.
		networks = append(networks, ipv6.NewProtocolWithOptions(ipv6.Options{}))
		routes = append(routes, tcpip.Route{Destination: header.IPv6EmptySubnet, NIC: 1})
	}
	ipstack := stack.New(stack.Options{
		NetworkProtocols:   networks,
		TransportProtocols: []stack.TransportProtocolFactory{tcp.NewProtocol, udp.NewProtocol},
	})
	defer ipstack.Close()
	defer link.Close()
	if err := ipstack.CreateNIC(1, link); err != nil {
		return errors.New(err.String())
	}
	if err := ipstack.SetPromiscuousMode(1, true); err != nil {
		return errors.New(err.String())
	}
	if err := ipstack.SetSpoofing(1, true); err != nil {
		return errors.New(err.String())
	}
	ipstack.SetRouteTable(routes)
	pool := newFlowPool(maxFlows, metrics)
	dialer := flowDialer
	// The forwarder silently drops SYNs beyond its own pending limit. Keep that
	// above maxFlows so hanging dials reach the pool, which can evict them.
	tcpForwarder := tcp.NewForwarder(ipstack, 1024*1024, 2*maxFlows, func(request *tcp.ForwarderRequest) {
		remote := target(request.ID())
		if !policy.allow(remote.Addr(), remote.Port()) {
			metrics.FlowRejections.Add(1)
			request.Complete(true)
			return
		}
		ctx, slot := pool.acquire(ctx)
		defer pool.release(slot)
		network, address := destination("tcp", remote)
		upstream, err := dialer.DialContext(ctx, network, address)
		if err != nil {
			metrics.DialFailures.Add(1)
			request.Complete(true)
			return
		}
		defer upstream.Close()
		var queue waiter.Queue
		ep, stackErr := request.CreateEndpoint(&queue)
		if stackErr != nil {
			request.Complete(true)
			return
		}
		// This TCP leg spans USB, not the upstream Internet RTT. Keep its
		// send window bounded so autotuning does not create a large backlog
		// and expensive outstanding-segment scans during sustained downloads.
		ep.SocketOptions().SetSendBufferSize(512*1024, true)
		request.Complete(false)
		downstream := gonet.NewTCPConn(&queue, ep)
		defer downstream.Close()
		bridge(ctx, downstream, upstream, false, tcpIdleLimit, slot)
	})
	ipstack.SetTransportProtocolHandler(tcp.ProtocolNumber, tcpForwarder.HandlePacket)
	udpForwarder := udp.NewForwarder(ipstack, func(request *udp.ForwarderRequest) bool {
		remote := target(request.ID())
		if !policy.allow(remote.Addr(), remote.Port()) {
			metrics.FlowRejections.Add(1)
			return false
		}
		ctx, slot := pool.acquire(ctx)
		var queue waiter.Queue
		ep, stackErr := request.CreateEndpoint(&queue)
		if stackErr != nil {
			pool.release(slot)
			return true
		}
		downstream := gonet.NewUDPConn(&queue, ep)
		idleLimit := udpIdleLimit(remote.Port())
		go func() {
			defer pool.release(slot)
			defer downstream.Close()
			network, address := destination("udp", remote)
			upstream, err := dialer.DialContext(ctx, network, address)
			if err != nil {
				metrics.DialFailures.Add(1)
				return
			}
			defer upstream.Close()
			// macOS limits UDP datagrams to the socket's send buffer, which defaults to 9 KiB.
			if runtime.GOOS == "darwin" {
				if err := upstream.(*net.UDPConn).SetWriteBuffer(udpBufferSize); err != nil {
					metrics.DialFailures.Add(1)
					return
				}
			}
			bridge(ctx, downstream, upstream, true, idleLimit, slot)
		}()
		return true
	})
	ipstack.SetTransportProtocolHandler(udp.ProtocolNumber, udpForwarder.HandlePacket)
	writerDone := make(chan error, 1)
	go func() {
		buffered := bufio.NewWriterSize(conn, 32768)
		for {
			packet := link.queue.read(ctx)
			if packet == nil {
				writerDone <- ctx.Err()
				return
			}
			for count := 0; ; count++ {
				conn.SetWriteDeadline(time.Now().Add(15 * time.Second))
				size, err := writePacketBuffer(buffered, packet)
				packet.DecRef()
				if err != nil {
					writerDone <- err
					cancel()
					return
				}
				metrics.OutPackets.Add(1)
				metrics.OutBytes.Add(uint64(size))
				if count >= 20 || buffered.Available() < mtu+2 {
					break
				}
				packet = link.queue.tryRead()
				if packet == nil {
					break
				}
			}
			// Never wait for another packet while an incomplete TLS batch is buffered.
			metrics.TransportFlushes.Add(1)
			if err := buffered.Flush(); err != nil {
				writerDone <- err
				cancel()
				return
			}
		}
	}()
	defer func() { cancel(); <-writerDone }()
	reader := bufio.NewReaderSize(conn, 65536)
	// One reused read buffer; MakeWithData below makes the netstack's own copy.
	scratch := make([]byte, mtu)
	for {
		data, err := readPacketInto(reader, scratch, mtu)
		if err != nil {
			return err
		}
		protocol := ipv4.ProtocolNumber
		if data[0]>>4 == 6 {
			// Android emits IPv6 control frames even on an IPv4-only VPN.
			// Count and discard them without terminating the session.
			if !policy.IPv6 || !forwardableIPv6(data) {
				metrics.UnsupportedIPv6.Add(1)
				continue
			}
			protocol = ipv6.ProtocolNumber
		}
		metrics.InPackets.Add(1)
		metrics.InBytes.Add(uint64(len(data)))
		packet := stack.NewPacketBuffer(stack.PacketBufferOptions{Payload: buffer.MakeWithData(data)})
		link.InjectInbound(protocol, packet)
		packet.DecRef()
	}
}

// Idle limits release flow slots, which TCP and UDP share. Android sends each
// plain-DNS lookup from a new source port, so DNS flows must expire quickly or a
// few lookups per second would fill the slots and evict idle TCP connections.
const (
	tcpIdleLimit        = 10 * time.Minute
	udpDefaultIdleLimit = 90 * time.Second
	dnsIdleLimit        = 10 * time.Second
)

// flowDialer is a variable so tests can simulate unresponsive hosts.
var flowDialer = net.Dialer{Timeout: 8 * time.Second}

func udpIdleLimit(port uint16) time.Duration {
	if port == 53 {
		return dnsIdleLimit
	}
	return udpDefaultIdleLimit
}

// bridge copies between left and right until either side fails or no data has
// moved for idleLimit. The idle check runs at about a third of the limit, at
// most every 10 seconds.
func bridge(parent context.Context, left, right net.Conn, datagram bool, idleLimit time.Duration, slot *flowSlot) {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	stop := context.AfterFunc(ctx, func() { left.Close(); right.Close() })
	defer stop()
	slot.touch()
	done := make(chan error, 2)
	copyTo := func(dst, src net.Conn) {
		size := 32 * 1024
		if datagram {
			size = udpBufferSize
		}
		data := make([]byte, size)
		for {
			n, err := src.Read(data)
			if n > 0 || (n == 0 && err == nil && datagram) {
				slot.touch()
				written, writeErr := dst.Write(data[:n])
				if writeErr != nil {
					done <- writeErr
					return
				}
				if written != n {
					done <- io.ErrShortWrite
					return
				}
			}
			if err != nil {
				if err == io.EOF && !datagram {
					if half, ok := dst.(interface{ CloseWrite() error }); ok {
						half.CloseWrite()
					}
				}
				done <- err
				return
			}
		}
	}
	go copyTo(left, right)
	go copyTo(right, left)
	timer := time.NewTicker(min(idleLimit/3, 10*time.Second))
	defer timer.Stop()
	for completed := 0; completed < 2; {
		select {
		case err := <-done:
			completed++
			if datagram || err != io.EOF {
				cancel()
			}
		case <-timer.C:
			if slot.idle() > idleLimit {
				cancel()
			}
		case <-ctx.Done():
			// The close callback wakes both blocked readers; drain their results.
			for ; completed < 2; completed++ {
				<-done
			}
		}
	}
}
