package relay

import (
	"context"
	"io"
	"net"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"gvisor.dev/gvisor/pkg/tcpip"
	"gvisor.dev/gvisor/pkg/tcpip/adapters/gonet"
	"gvisor.dev/gvisor/pkg/tcpip/network/ipv4"
	"gvisor.dev/gvisor/pkg/tcpip/stack"
)

var relayHost = tcpip.AddrFrom4([4]byte{10, 0, 2, 2})

// echoServers starts local TCP and UDP echo servers and returns their ports.
func echoServers(t *testing.T) (uint16, uint16) {
	t.Helper()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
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
	packets, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { packets.Close() })
	go func() {
		data := make([]byte, 1500)
		for {
			n, addr, err := packets.ReadFrom(data)
			if err != nil {
				return
			}
			packets.WriteTo(data[:n], addr)
		}
	}()
	return uint16(listener.Addr().(*net.TCPAddr).Port), uint16(packets.LocalAddr().(*net.UDPAddr).Port)
}

func dialPhoneTCP(parent context.Context, s *stack.Stack, address tcpip.Address, port uint16) (net.Conn, error) {
	ctx, cancel := context.WithTimeout(parent, 3*time.Second)
	defer cancel()
	conn, err := gonet.DialContextTCP(ctx, s, tcpip.FullAddress{NIC: 1, Addr: address, Port: port}, ipv4.ProtocolNumber)
	if err != nil {
		return nil, err // a nil *gonet.TCPConn must not become a non-nil net.Conn
	}
	return conn, nil
}

func requireEcho(t *testing.T, conn net.Conn, name string) {
	t.Helper()
	conn.SetDeadline(time.Now().Add(3 * time.Second))
	if _, err := io.WriteString(conn, "ping"); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	reply := make([]byte, 4)
	if _, err := io.ReadFull(conn, reply); err != nil || string(reply) != "ping" {
		t.Fatalf("%s: reply %q, %v", name, reply, err)
	}
}

func openTCPEcho(t *testing.T, s *stack.Stack, port uint16, name string) net.Conn {
	t.Helper()
	conn, err := dialPhoneTCP(context.Background(), s, relayHost, port)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	t.Cleanup(func() { conn.Close() })
	requireEcho(t, conn, name)
	return conn
}

func openUDPEcho(t *testing.T, s *stack.Stack, port uint16, name string) {
	t.Helper()
	conn, err := gonet.DialUDP(s, nil, &tcpip.FullAddress{NIC: 1, Addr: relayHost, Port: port}, ipv4.ProtocolNumber)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	t.Cleanup(func() { conn.Close() })
	requireEcho(t, conn, name)
}

// The client cleanup also checks that every slot is released exactly once.
func TestFullFlowPoolMakesRoomForNewFlows(t *testing.T) {
	tcpPort, udpPort := echoServers(t)
	s, metrics := testClientPolicy(t, true, Policy{DiagnosticPorts: map[uint16]bool{tcpPort: true, udpPort: true}})
	// The transfer is the oldest flow, so only its activity can protect it.
	transfer := openTCPEcho(t, s, tcpPort, "transfer")
	for i := 1; i < maxFlows; i++ {
		openTCPEcho(t, s, tcpPort, "idle flow")
	}
	requireEcho(t, transfer, "transfer")
	if active := metrics.ActiveFlows.Load(); active != maxFlows {
		t.Fatalf("pool holds %d flows, want %d", active, maxFlows)
	}

	// A destination the policy denies must not cost another flow its slot.
	if conn, err := dialPhoneTCP(context.Background(), s, relayHost, 1); err == nil {
		conn.Close()
		t.Fatal("denied destination accepted")
	}
	if rejected, evicted := metrics.FlowRejections.Load(), metrics.FlowEvictions.Load(); rejected != 1 || evicted != 0 {
		t.Fatalf("after a denied flow: %d rejections, %d evictions", rejected, evicted)
	}

	openTCPEcho(t, s, tcpPort, "new TCP flow")
	openUDPEcho(t, s, udpPort, "new UDP lookup")
	if evicted := metrics.FlowEvictions.Load(); evicted != 2 {
		t.Fatalf("two new flows evicted %d flows", evicted)
	}
	// Replace the whole pool while the transfer stays active.
	for i := 0; i < maxFlows+20; i++ {
		openUDPEcho(t, s, udpPort, "burst flow")
		if i%20 == 0 {
			requireEcho(t, transfer, "transfer during burst")
		}
		if active := metrics.ActiveFlows.Load(); active > maxFlows {
			t.Fatalf("pool holds %d flows, cap is %d", active, maxFlows)
		}
	}
	requireEcho(t, transfer, "transfer after burst")
	if rejected := metrics.FlowRejections.Load(); rejected != 1 {
		t.Fatalf("%d flows were refused, want only the denied one", rejected)
	}
}

func TestHangingDialsDoNotBlockNewFlows(t *testing.T) {
	tcpPort, udpPort := echoServers(t)
	original := flowDialer
	flowDialer.ControlContext = func(ctx context.Context, _, address string, _ syscall.RawConn) error {
		if strings.HasPrefix(address, "192.0.2.1:") {
			<-ctx.Done() // an unresponsive host
			return ctx.Err()
		}
		return nil
	}
	t.Cleanup(func() { flowDialer = original })
	s, metrics := testClientVersion(t, true)

	phoneCtx, hangUp := context.WithCancel(context.Background())
	var dials sync.WaitGroup
	t.Cleanup(func() { hangUp(); dials.Wait() })
	for i := 0; i < maxFlows; i++ {
		dials.Go(func() {
			if conn, err := dialPhoneTCP(phoneCtx, s, tcpip.AddrFrom4([4]byte{192, 0, 2, 1}), 443); err == nil {
				conn.Close()
				t.Error("unresponsive host accepted a connection")
			}
		})
	}
	for deadline := time.Now().Add(2 * time.Second); metrics.ActiveFlows.Load() < maxFlows && time.Now().Before(deadline); {
		time.Sleep(time.Millisecond)
	}
	openUDPEcho(t, s, udpPort, "new UDP lookup")
	openTCPEcho(t, s, tcpPort, "new TCP flow")
	if metrics.FlowEvictions.Load() == 0 {
		t.Fatal("the dials never filled the pool")
	}
}

func TestFlowPoolEvictsLongestIdleAndReleasesOnce(t *testing.T) {
	metrics := &Metrics{}
	pool := newFlowPool(2, metrics)
	firstCtx, first := pool.acquire(context.Background())
	secondCtx, second := pool.acquire(context.Background())
	first.last.Store(2)
	second.last.Store(1)
	thirdCtx, third := pool.acquire(context.Background())
	if secondCtx.Err() == nil || firstCtx.Err() != nil || thirdCtx.Err() != nil {
		t.Fatal("eviction did not pick the longest idle flow")
	}
	pool.release(second) // the evicted flow finishes after losing its slot
	if active := metrics.ActiveFlows.Load(); active != 2 || len(pool.slots) != 2 {
		t.Fatalf("evicted flow released its slot twice: %d active, %d slots", active, len(pool.slots))
	}
	pool.release(first)
	pool.release(third)
	if active := metrics.ActiveFlows.Load(); active != 0 || len(pool.slots) != 0 {
		t.Fatalf("slots leaked: %d active, %d slots", active, len(pool.slots))
	}

	var flows sync.WaitGroup
	for i := 0; i < 200; i++ {
		flows.Go(func() {
			_, slot := pool.acquire(context.Background())
			if active := metrics.ActiveFlows.Load(); active > 2 {
				t.Errorf("%d flows active, cap is 2", active)
			}
			slot.touch()
			pool.release(slot)
		})
	}
	flows.Wait()
	if active := metrics.ActiveFlows.Load(); active != 0 || len(pool.slots) != 0 {
		t.Fatalf("slots leaked: %d active, %d slots", active, len(pool.slots))
	}
}
