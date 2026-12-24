package securetunnel

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/binary"
	"io"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/enesoglu/android-usb-reverse-tethering/internal/identity"
	"github.com/enesoglu/android-usb-reverse-tethering/internal/relay"
	"gvisor.dev/gvisor/pkg/buffer"
	"gvisor.dev/gvisor/pkg/tcpip"
	"gvisor.dev/gvisor/pkg/tcpip/adapters/gonet"
	"gvisor.dev/gvisor/pkg/tcpip/header"
	"gvisor.dev/gvisor/pkg/tcpip/link/channel"
	"gvisor.dev/gvisor/pkg/tcpip/network/ipv4"
	"gvisor.dev/gvisor/pkg/tcpip/stack"
	"gvisor.dev/gvisor/pkg/tcpip/transport/tcp"
)

// These benchmarks send synthetic data through TLS, the relay and host sockets
// on loopback. They compare builds on one machine; they say nothing about USB,
// Android or Internet speed. scripts/compare-speed.py runs them in CI.

const (
	speedFlows = 8
	speedChunk = 64 * 1024
)

func BenchmarkTunnelDownload(b *testing.B) { benchmarkTunnel(b, false) }
func BenchmarkTunnelUpload(b *testing.B)   { benchmarkTunnel(b, true) }

func benchmarkTunnel(b *testing.B, upload bool) {
	server, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		b.Fatal(err)
	}
	defer server.Close()
	port := uint16(server.Addr().(*net.TCPAddr).Port)
	phone := newSpeedPhone(b, port)

	// Every flow moves an exact number of bytes, which its receiver confirms.
	size := func(flow int) int64 {
		chunks := b.N / speedFlows
		if flow < b.N%speedFlows {
			chunks++
		}
		return int64(chunks) * speedChunk
	}
	go func() {
		for {
			conn, err := server.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				var want int64
				if binary.Read(conn, binary.BigEndian, &want) != nil {
					return
				}
				if upload {
					got, _ := io.CopyBuffer(onlyWriter{io.Discard}, io.LimitReader(conn, want), make([]byte, speedChunk))
					binary.Write(conn, binary.BigEndian, got)
				} else {
					sendZeros(conn, want)
				}
			}()
		}
	}()

	b.SetBytes(speedChunk)
	b.ResetTimer()
	var flows sync.WaitGroup
	for flow := range speedFlows {
		flows.Go(func() {
			want := size(flow)
			conn, err := gonet.DialContextTCP(b.Context(), phone, tcpip.FullAddress{NIC: 1, Addr: tcpip.AddrFrom4([4]byte{10, 0, 2, 2}), Port: port}, ipv4.ProtocolNumber)
			if err != nil {
				b.Error(err)
				return
			}
			defer conn.Close()
			conn.SetDeadline(time.Now().Add(time.Minute))
			if err := binary.Write(conn, binary.BigEndian, want); err != nil {
				b.Error(err)
				return
			}
			var got int64
			if upload {
				if err = sendZeros(conn, want); err == nil {
					err = binary.Read(conn, binary.BigEndian, &got)
				}
			} else {
				got, err = io.CopyBuffer(onlyWriter{io.Discard}, conn, make([]byte, speedChunk))
			}
			if err != nil || got != want {
				b.Errorf("receiver confirmed %d of %d bytes: %v", got, want, err)
			}
		})
	}
	flows.Wait()
	b.StopTimer()
}

// onlyWriter hides io.Discard's ReadFrom, which would copy in small blocks.
type onlyWriter struct{ io.Writer }

func sendZeros(conn net.Conn, count int64) error {
	data := make([]byte, speedChunk)
	for ; count > 0; count -= speedChunk {
		if _, err := conn.Write(data); err != nil {
			return err
		}
	}
	return nil
}

// newSpeedPhone connects a simulated phone network stack through Serve.
func newSpeedPhone(b *testing.B, port uint16) *stack.Stack {
	b.Helper()
	host, err := identity.New()
	if err != nil {
		b.Fatal(err)
	}
	phone, err := identity.New()
	if err != nil {
		b.Fatal(err)
	}
	nonce := bytes.Repeat([]byte{7}, 32)
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		b.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	var running sync.WaitGroup
	running.Go(func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		Serve(ctx, conn, host, phone.Pin, nonce, &relay.Metrics{}, relay.Policy{DiagnosticPorts: map[uint16]bool{port: true}}, func(string) error { return nil })
	})
	b.Cleanup(func() { cancel(); listener.Close(); running.Wait() })

	// The benchmark created this host itself, so it does not check the pin.
	tunnel, err := tls.Dial("tcp", listener.Addr().String(), &tls.Config{InsecureSkipVerify: true, Certificates: []tls.Certificate{phone.Certificate}, MinVersion: tls.VersionTLS13, NextProtos: []string{"usb-relay/2"}})
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { tunnel.Close() })
	hello := binary.BigEndian.AppendUint16(append([]byte("URV3"), nonce...), relay.MTU)
	if _, err := tunnel.Write(hello); err != nil {
		b.Fatal(err)
	}
	var reply [6]byte
	if _, err := io.ReadFull(tunnel, reply[:]); err != nil || string(reply[:4]) != "URV3" {
		b.Fatalf("handshake: %q %v", reply, err)
	}

	link := channel.New(1024, relay.MTU, "")
	netstack := stack.New(stack.Options{NetworkProtocols: []stack.NetworkProtocolFactory{ipv4.NewProtocol}, TransportProtocols: []stack.TransportProtocolFactory{tcp.NewProtocol}})
	b.Cleanup(netstack.Close)
	if err := netstack.CreateNIC(1, link); err != nil {
		b.Fatal(err)
	}
	address := tcpip.ProtocolAddress{Protocol: ipv4.ProtocolNumber, AddressWithPrefix: tcpip.AddressWithPrefix{Address: tcpip.AddrFrom4([4]byte{10, 100, 0, 2}), PrefixLen: 32}}
	if err := netstack.AddProtocolAddress(1, address, stack.AddressProperties{}); err != nil {
		b.Fatal(err)
	}
	netstack.SetRouteTable([]tcpip.Route{{Destination: header.IPv4EmptySubnet, NIC: 1}})
	go func() {
		for {
			packet := link.ReadContext(ctx)
			if packet == nil {
				return
			}
			view := packet.ToView()
			err := relay.WritePacket(tunnel, view.AsSlice())
			view.Release()
			packet.DecRef()
			if err != nil {
				return
			}
		}
	}()
	go func() {
		for {
			data, err := relay.ReadPacket(tunnel)
			if err != nil {
				return
			}
			packet := stack.NewPacketBuffer(stack.PacketBufferOptions{Payload: buffer.MakeWithData(data)})
			link.InjectInbound(ipv4.ProtocolNumber, packet)
			packet.DecRef()
		}
	}()
	return netstack
}
