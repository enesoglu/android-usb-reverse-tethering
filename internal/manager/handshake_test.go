package manager

import (
	"context"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/enesoglu/android-usb-reverse-tethering/internal/adb"
	"github.com/enesoglu/android-usb-reverse-tethering/internal/identity"
	"github.com/enesoglu/android-usb-reverse-tethering/internal/relay"
	"github.com/enesoglu/android-usb-reverse-tethering/internal/securetunnel"
)

// eventLimit is shorter than the 8 s TLS timeout, so waiting for a silent peer
// to time out fails these tests.
const eventLimit = 4 * time.Second

// startSession runs a session without the fake phone; the test dials instead.
func startSession(t *testing.T, m *Manager, f *fakeADB, ctx context.Context, expected string) (*session, adb.Provision, <-chan error) {
	t.Helper()
	provisioned := make(chan adb.Provision, 1)
	f.skipPhone = true
	f.prepared = func(p adb.Provision) { provisioned <- p }
	s := &session{device: f.devices[0]}
	m.mu.Lock()
	m.active = s
	m.mu.Unlock()
	ctx, cancel := context.WithCancel(ctx)
	ended := make(chan error, 1)
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		ended <- m.runSession(ctx, s, expected, true, false, m.config.Settings, 20*time.Second)
	}()
	t.Cleanup(func() { cancel(); <-stopped })
	return s, <-provisioned, ended
}

func dialSilent(t *testing.T, p adb.Provision, count int) []net.Conn {
	t.Helper()
	var conns []net.Conn
	for range count {
		conn, err := net.Dial("tcp", "127.0.0.1:"+strconv.Itoa(p.Port))
		if err != nil {
			t.Errorf("silent peer could not connect: %v", err)
			return conns
		}
		t.Cleanup(func() { conn.Close() })
		conns = append(conns, conn)
	}
	return conns
}

func requireClosed(t *testing.T, conn net.Conn) {
	t.Helper()
	conn.SetReadDeadline(time.Now().Add(eventLimit))
	_, err := conn.Read(make([]byte, 1))
	var timeout net.Error
	if err == nil || errors.As(err, &timeout) && timeout.Timeout() {
		t.Errorf("connection was not closed: %v", err)
	}
}

func sendNonce(t *testing.T, conn net.Conn, p adb.Provision) {
	t.Helper()
	nonce, _ := hex.DecodeString(p.Nonce)
	conn.SetDeadline(time.Now().Add(eventLimit))
	if _, err := conn.Write(append([]byte("URV2"), nonce...)); err != nil {
		t.Errorf("send nonce: %v", err)
	}
}

func accepted(conn net.Conn) bool {
	var reply [4]byte
	_, err := io.ReadFull(conn, reply[:])
	return err == nil && string(reply[:]) == "URV2"
}

func waitEnded(t *testing.T, ended <-chan error) error {
	t.Helper()
	select {
	case err := <-ended:
		return err
	case <-time.After(eventLimit):
		t.Fatal("session did not end")
		return nil
	}
}

func TestSilentPeersDoNotBlockPhone(t *testing.T) {
	for name, count := range map[string]int{"few": 3, "flood": 3 * maxPendingPeers} {
		t.Run(name, func(t *testing.T) {
			m, f, ctx := fixture(t, true)
			silent := make(chan []net.Conn, 1)
			f.beforePhone = func(p adb.Provision) { silent <- dialSilent(t, p, count) }
			m.poll(ctx)
			waitFor(t, func() bool { return m.Snapshot().State == "connected" })
			for _, conn := range <-silent {
				requireClosed(t, conn)
			}
		})
	}
}

// floodedConn floods the listener when the phone sends its certificate, after
// the server has already read its first bytes.
type floodedConn struct {
	net.Conn
	writes int
	flood  func()
}

func (c *floodedConn) Write(data []byte) (int, error) {
	if c.writes++; c.writes == 2 {
		c.flood()
	}
	return c.Conn.Write(data)
}

func TestSilentFloodDoesNotEvictHandshakingPhone(t *testing.T) {
	m, f, ctx := fixture(t, true)
	_, p, _ := startSession(t, m, f, ctx, f.phone.Pin)
	raw := dialSilent(t, p, 1)[0]
	conn := tls.Client(&floodedConn{Conn: raw, flood: func() {
		silent := dialSilent(t, p, 2*maxPendingPeers)
		requireClosed(t, silent[0]) // The flood has filled every slot.
	}}, phoneTLS(p, f.phone))
	sendNonce(t, conn, p)
	if !accepted(conn) {
		t.Fatal("silent peers displaced a phone that was authenticating")
	}
}

func TestOnlyOneAuthenticatedPeerWins(t *testing.T) {
	m, f, ctx := fixture(t, false)
	saves := 0
	m.save = func(Config) error { saves++; return nil }
	s, p, ended := startSession(t, m, f, ctx, "")
	silent := dialSilent(t, p, 1)[0]
	var peers [2]*tls.Conn
	for i := range peers {
		conn, err := dialPhone(p, f.phone)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		peers[i] = conn
	}
	results := make(chan int, len(peers))
	for i, conn := range peers {
		go func() {
			sendNonce(t, conn, p)
			if !accepted(conn) {
				i = -1
			}
			results <- i
		}()
	}
	winner := max(<-results, <-results)
	if winner < 0 {
		t.Fatal("no peer was accepted")
	}
	requireClosed(t, peers[1-winner])
	requireClosed(t, silent)
	select {
	case err := <-ended:
		t.Fatalf("a losing peer ended the session: %v", err)
	default:
	}
	if _, err := peers[winner].Write([]byte{0, 0, 1}); err != nil {
		t.Fatal(err)
	}
	if err := waitEnded(t, ended); !errors.Is(err, relay.ErrPeerDisconnected) {
		t.Fatalf("session returned %v, want the winner's result", err)
	}
	if saves != 1 || len(m.config.Trusted) != 1 {
		t.Fatalf("pairing saved %d times for %d phones, want once", saves, len(m.config.Trusted))
	}
	if s.metrics.InPackets.Load() != 0 || s.metrics.ActiveFlows.Load() != 0 {
		t.Fatal("a losing peer changed the session metrics")
	}
}

func TestWrongNonceDoesNotEndSession(t *testing.T) {
	m, f, ctx := fixture(t, true)
	_, p, _ := startSession(t, m, f, ctx, f.phone.Pin)
	wrong, err := dialPhone(p, f.phone)
	if err != nil {
		t.Fatal(err)
	}
	defer wrong.Close()
	sendNonce(t, wrong, adb.Provision{Nonce: hex.EncodeToString(make([]byte, 32))})
	if accepted(wrong) {
		t.Fatal("wrong nonce accepted")
	}
	conn, err := dialPhone(p, f.phone)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	sendNonce(t, conn, p)
	if !accepted(conn) {
		t.Fatal("a wrong nonce ended the session")
	}
}

func TestChangedIdentityEndsSessionWithSilentPeers(t *testing.T) {
	m, f, ctx := fixture(t, true)
	_, p, ended := startSession(t, m, f, ctx, f.phone.Pin)
	silent := dialSilent(t, p, 1)[0]
	other, _ := identity.New()
	conn, err := dialPhone(p, other)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	sendNonce(t, conn, p)
	if err := waitEnded(t, ended); !errors.Is(err, securetunnel.ErrIdentityChanged) {
		t.Fatalf("session returned %v, want %v", err, securetunnel.ErrIdentityChanged)
	}
	requireClosed(t, silent)
}

func TestCancelledSessionClosesPendingPeers(t *testing.T) {
	m, f, ctx := fixture(t, true)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	_, p, ended := startSession(t, m, f, ctx, f.phone.Pin)
	silent := dialSilent(t, p, 2)
	cancel()
	if err := waitEnded(t, ended); !errors.Is(err, context.Canceled) {
		t.Fatalf("session returned %v, want %v", err, context.Canceled)
	}
	for _, conn := range silent {
		requireClosed(t, conn)
	}
}

func portBound(p adb.Provision) bool {
	listener, err := net.Listen("tcp4", "127.0.0.1:"+strconv.Itoa(p.Port))
	if err == nil {
		listener.Close()
	}
	return err != nil
}

func TestCancelledSessionKeepsPortUntilMappingIsRemoved(t *testing.T) {
	m, f, ctx := fixture(t, true)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	bound := false
	_, p, ended := startSession(t, m, f, ctx, f.phone.Pin)
	f.mu.Lock()
	f.closing = func() { bound = portBound(p) }
	f.mu.Unlock()
	cancel()
	waitEnded(t, ended)
	if !bound {
		t.Fatal("PC port was freed before the mapping was removed")
	}
}

func TestMappingIsRemovedOnceAuthenticated(t *testing.T) {
	for _, removed := range []bool{true, false} {
		t.Run(strconv.FormatBool(removed), func(t *testing.T) {
			m, f, ctx := fixture(t, true)
			releasing, finished := make(chan struct{}), make(chan struct{})
			finish := sync.OnceFunc(func() { close(finished) })
			defer finish()
			f.release = func() bool {
				m.Snapshot() // Deadlocks if the manager lock is held.
				close(releasing)
				<-finished
				return removed
			}
			_, p, ended := startSession(t, m, f, ctx, f.phone.Pin)
			boundAtClose := false
			f.mu.Lock()
			f.closing = func() { boundAtClose = portBound(p) }
			f.mu.Unlock()
			conn, err := dialPhone(p, f.phone)
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			sendNonce(t, conn, p)
			if !accepted(conn) {
				t.Fatal("phone was not accepted")
			}
			select {
			case <-releasing:
			case <-time.After(eventLimit):
				t.Fatal("mapping was not removed after authentication")
			}
			if !portBound(p) {
				t.Fatal("PC port was freed before the mapping was removed")
			}
			finish()
			if removed {
				waitFor(t, func() bool {
					probe, err := net.Dial("tcp", "127.0.0.1:"+strconv.Itoa(p.Port))
					if err == nil {
						probe.Close()
					}
					return err != nil
				})
			}
			f.mu.Lock()
			cleaned := f.cleaned
			f.mu.Unlock()
			if cleaned != 0 {
				t.Fatal("companion was stopped while the tunnel was running")
			}
			if _, err := conn.Write([]byte{0, 0, 1}); err != nil {
				t.Fatal(err)
			}
			if err := waitEnded(t, ended); !errors.Is(err, relay.ErrPeerDisconnected) {
				t.Fatalf("session returned %v", err)
			}
			if f.cleaned != 1 {
				t.Fatal("session end did not close the lease")
			}
			if !removed && !boundAtClose {
				t.Fatal("PC port was freed while the mapping remained")
			}
		})
	}
}
