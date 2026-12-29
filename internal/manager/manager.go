// Package manager owns pairing, reconnect policy and a single active USB session.
package manager

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"github.com/enesoglu/android-usb-reverse-tethering/internal/adb"
	"github.com/enesoglu/android-usb-reverse-tethering/internal/identity"
	"github.com/enesoglu/android-usb-reverse-tethering/internal/relay"
	"github.com/enesoglu/android-usb-reverse-tethering/internal/securetunnel"
	"maps"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Backend is the tested seam between device policy and ADB side effects.
type Backend interface {
	List(context.Context) ([]adb.Device, error)
	Prepare(context.Context, adb.Device, adb.Provision, bool) (*adb.Lease, error)
	USBState(context.Context, string) (string, error)
	SetUSBFunction(context.Context, string, string) error
	TetherInternet(context.Context, string) (online, otherRoute bool)
	TetherInterface(context.Context, string) (index uint32, err error)
	InterfaceBytes(index uint32) (received, sent uint64, err error)
}
type Settings struct {
	ADBPath          string `json:"adbPath"`
	AutoConnect      bool   `json:"autoConnect"`
	StartWithWindows bool   `json:"startWithWindows"`
	StartMinimized   bool   `json:"startMinimized"`
	MinimizeToTray   bool   `json:"minimizeToTray"`
	CloseToTray      bool   `json:"closeToTray"`
	AllowLAN         bool   `json:"allowLAN"`
	AllowIPv6        bool   `json:"allowIPv6"`
	DNS              string `json:"dns"`
}
type Trusted struct {
	Serial   string    `json:"serial"`
	Model    string    `json:"model"`
	Pin      string    `json:"pin"`
	PairedAt time.Time `json:"pairedAt"`
}
type Config struct {
	Settings     Settings          `json:"settings"`
	Trusted      []Trusted         `json:"trusted"`
	PhoneShares  map[string]string `json:"phoneShares,omitempty"`
	PhoneSharing *phoneSharing     `json:"phoneSharing,omitempty"` // Legacy single-phone settings.
}

func DefaultConfig() Config {
	return Config{Settings: Settings{AutoConnect: true, MinimizeToTray: true, CloseToTray: true, DNS: "1.1.1.1"}}
}

type Device struct {
	adb.Device
	Trusted             bool   `json:"trusted"`
	Pin                 string `json:"pin,omitempty"`
	PhoneSharingMessage string `json:"phoneSharingMessage,omitempty"`
	// Traffic is absent when the computer cannot read the phone's adapter.
	Traffic *Traffic `json:"traffic,omitempty"`
}
type Snapshot struct {
	TCPQueueWaits    uint64    `json:"tcpQueueWaits"`
	TransportPackets uint64    `json:"transportPackets"`
	TransportFlushes uint64    `json:"transportFlushes"`
	State            string    `json:"state"`
	Message          string    `json:"message"`
	Devices          []Device  `json:"devices"`
	Trusted          []Trusted `json:"trusted"`
	Settings         Settings  `json:"settings"`
	Serial           string    `json:"serial"`
	HostPin          string    `json:"hostPin"`
	DownloadMbps     float64   `json:"downloadMbps"`
	UploadMbps       float64   `json:"uploadMbps"`
	DownloadBytes    uint64    `json:"downloadBytes"`
	UploadBytes      uint64    `json:"uploadBytes"`
	QueueRejections  uint64    `json:"queueRejections"`
	ActiveFlows      int64     `json:"activeFlows"`
	UptimeSeconds    int64     `json:"uptimeSeconds"`
	PhoneSwitching   bool      `json:"phoneSwitching"`
}
type session struct {
	device           adb.Device
	cancel           context.CancelFunc
	done             chan struct{}
	metrics          relay.Metrics
	started          time.Time
	connected        bool
	lastIn, lastOut  uint64
	lastSample       time.Time
	downRate, upRate float64
}

const phoneStartupTimeout = 30 * time.Second

// maxPendingPeers bounds the connections that authenticate at the same time.
const maxPendingPeers = 16

// pendingPeer is an accepted connection that records whether it has sent data.
type pendingPeer struct {
	net.Conn
	spoke atomic.Bool
}

func (p *pendingPeer) Read(data []byte) (int, error) {
	n, err := p.Conn.Read(data)
	if n > 0 && !p.spoke.Load() {
		p.spoke.Store(true)
	}
	return n, err
}

var errPhoneStartupTimeout = errors.New(msgPhoneStartupTimeout)

// errDuplicateSerial reports a serial that ADB lists on several transports,
// which cannot be traced to one phone.
var errDuplicateSerial = errors.New("more than one ADB transport has that serial; disconnect the duplicate")

type Manager struct {
	mu                 sync.Mutex
	backend            Backend
	host               identity.Identity
	config             Config
	save               func(Config) error
	ctx                context.Context
	devices            []adb.Device
	devicesListed      bool // Distinguishes no phones from no successful poll yet.
	active             *session
	state, message     string
	suppressed         map[string]bool
	attempts           map[string]int
	retry              map[string]time.Time
	shutdown           sync.WaitGroup
	bootID             string
	closed             bool
	diagnosticPorts    map[uint16]bool
	hasIPv6            func() bool // Replaced in tests.
	phoneSwitching     bool
	phoneSwitchMessage string
	sharingMessages    map[string]string
	phoneTraffic       map[string]*phoneTraffic
	resumeSerial       string
	resumeUntil        time.Time
}

func New(backend Backend, host identity.Identity, config Config, save func(Config) error) *Manager {
	boot := make([]byte, 16)
	if _, err := rand.Read(boot); err != nil {
		panic("secure random source unavailable")
	}
	if legacy := config.PhoneSharing; legacy != nil {
		shares := make(map[string]string, len(config.PhoneShares)+1)
		maps.Copy(shares, config.PhoneShares)
		if _, exists := shares[legacy.Serial]; !exists {
			shares[legacy.Serial] = legacy.RestoreFunction
		}
		config.PhoneShares = shares
		config.PhoneSharing = nil
	}
	return &Manager{hasIPv6: relay.HostHasIPv6, bootID: hex.EncodeToString(boot), backend: backend, host: host, config: config, save: save, state: "disconnected", message: msgConnectPhoneToBegin, suppressed: map[string]bool{}, attempts: map[string]int{}, retry: map[string]time.Time{}, sharingMessages: map[string]string{}, phoneTraffic: map[string]*phoneTraffic{}}
}
func (m *Manager) Run(ctx context.Context) {
	m.mu.Lock()
	m.ctx = ctx
	m.mu.Unlock()
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		m.poll(ctx)
		select {
		case <-ctx.Done():
			m.mu.Lock()
			m.closed = true
			if m.active != nil {
				m.active.cancel()
			}
			m.mu.Unlock()
			m.shutdown.Wait()
			return
		case <-ticker.C:
		}
	}
}
func (m *Manager) poll(ctx context.Context) {
	devices, err := m.backend.List(ctx)
	m.mu.Lock()
	defer m.mu.Unlock()
	if err != nil {
		if m.active == nil && !m.phoneSwitching {
			m.state = "adb_unavailable"
			m.message = err.Error()
		}
		return
	}
	// A serial that ADB lists on several transports may belong to several
	// phones. It is ambiguous: no transport change is derived from it and it
	// stays disconnected until ADB reports it on one transport again. Diffing
	// also skips a serial that was duplicated in the previous poll, whose
	// remembered transport is only whichever ADB listed last.
	ambiguous := duplicateSerials(m.devices, devices)
	duplicated := duplicateSerials(devices)
	previous := map[string]string{}
	for _, d := range m.devices {
		previous[d.Serial] = d.Transport
	}
	for _, d := range devices {
		if ambiguous[d.Serial] {
			continue
		}
		if prior, ok := previous[d.Serial]; ok && prior != d.Transport {
			if !m.phoneSwitching {
				delete(m.sharingMessages, d.Serial)
			}
			delete(m.phoneTraffic, d.Serial)
			delete(m.suppressed, d.Serial)
			delete(m.retry, d.Serial)
		}
	}
	m.devices = devices
	m.devicesListed = true
	if len(devices) > 0 && m.message == msgConnectPhoneToBegin {
		m.message = msgSelectUSBPhoneToConnect
	}
	present := map[string]bool{}
	ready := map[string]bool{}
	for _, d := range devices {
		present[d.Serial] = true
		if duplicated[d.Serial] {
			continue // A serial on several transports is ready for nothing.
		}
		ready[d.Serial] = d.State == "device"
	}
	for id := range m.suppressed {
		if !present[id] {
			delete(m.suppressed, id)
			delete(m.retry, id)
			delete(m.attempts, id)
		}
	}
	m.reconcilePhoneSharing(ctx, ready)
	m.samplePhoneTraffic(ctx, ready)
	if m.active != nil {
		// The session owns one exact transport. A twin transport with the
		// same serial must not look like its phone leaving, and only its own
		// transport disappearing or leaving the "device" state ends it.
		alive := slices.ContainsFunc(devices, func(d adb.Device) bool {
			return d.Serial == m.active.device.Serial && d.Transport == m.active.device.Transport && d.State == "device"
		})
		if !alive {
			m.active.cancel()
			m.state = "reconnecting"
			m.message = msgUSBDisconnectedWaiting
		}
		return
	}
	if m.resumeSerial != "" && !time.Now().Before(m.resumeUntil) {
		m.resumeSerial = ""
		m.message = msgPhoneDidNotReturn
	}
	if m.phoneSwitching {
		return
	}
	for _, d := range devices {
		if duplicated[d.Serial] || m.isSharing(d.Serial) || (ready[m.resumeSerial] && d.Serial != m.resumeSerial) {
			continue
		}
		if (m.config.Settings.AutoConnect || m.resumeSerial == d.Serial) && d.State == "device" && !m.suppressed[d.Serial] && m.trust(d.Serial).Pin != "" && !time.Now().Before(m.retry[d.Serial]) {
			m.resumeSerial = ""
			m.start(d, true, true)
			return
		}
	}
	if m.state == "adb_unavailable" || m.state == "reconnecting" {
		m.state = "disconnected"
		m.message = msgWaitingForTrustedPhone
	}
}

// duplicateSerials returns the serials that any one of the lists reports on
// more than one transport. ADB listing a serial twice means the phone behind
// it cannot be identified, so the manager neither connects that serial nor
// derives a transport change from it until ADB reports it once again.
func duplicateSerials(lists ...[]adb.Device) map[string]bool {
	duplicates := map[string]bool{}
	for _, list := range lists {
		counts := map[string]int{}
		for _, d := range list {
			counts[d.Serial]++
		}
		for serial, count := range counts {
			if count > 1 {
				duplicates[serial] = true
			}
		}
	}
	return duplicates
}
func (m *Manager) trust(serial string) Trusted {
	for _, t := range m.config.Trusted {
		if t.Serial == serial {
			return t
		}
	}
	return Trusted{}
}
func (m *Manager) Connect(serial string, remember bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.ctx == nil || m.closed || m.ctx.Err() != nil {
		return errors.New("device manager is starting")
	}
	if m.phoneSwitching {
		return errors.New("wait for the USB mode to finish switching")
	}
	if m.isSharing(serial) {
		return errors.New("choose Use PC internet to exit this phone's sharing mode")
	}
	if m.active != nil {
		return errors.New("disconnect the active phone first")
	}
	if duplicateSerials(m.devices)[serial] {
		return errDuplicateSerial
	}
	for _, d := range m.devices {
		if d.Serial == serial {
			if d.State != "device" {
				return errors.New("approve USB debugging on the phone first")
			}
			delete(m.suppressed, serial)
			m.resumeSerial = ""
			m.start(d, remember, false)
			return nil
		}
	}
	return errors.New("phone is no longer connected")
}
func (m *Manager) start(device adb.Device, remember, automatic bool) {
	ctx, cancel := context.WithCancel(m.ctx)
	s := &session{device: device, cancel: cancel, done: make(chan struct{}), lastSample: time.Now()}
	m.active = s
	m.state = "connecting"
	m.message = msgPreparingEncryptedConnection
	expected := m.trust(device.Serial).Pin
	settings := m.config.Settings
	m.shutdown.Add(1)
	go func() {
		defer m.shutdown.Done()
		defer close(s.done)
		defer cancel()
		err := m.runSession(ctx, s, expected, remember, automatic, settings, phoneStartupTimeout)
		m.mu.Lock()
		defer m.mu.Unlock()
		if m.active != s {
			return
		}
		m.active = nil
		if m.isSharing(device.Serial) {
			m.state = "disconnected"
			m.message = msgSelectPhoneToConnect
			return
		}
		if errors.Is(err, relay.ErrPeerDisconnected) {
			m.suppressed[device.Serial] = true
			m.state = "disconnected"
			m.message = msgDisconnectedFromPhone
			return
		}
		if errors.Is(err, securetunnel.ErrIdentityChanged) {
			m.suppressed[device.Serial] = true
			m.state = "security_error"
			m.message = msgPhoneIdentityChanged
			return
		}
		if m.suppressed[device.Serial] || m.ctx.Err() != nil {
			m.state = "disconnected"
			m.message = msgDisconnected
			return
		}
		if errors.Is(err, errPhoneStartupTimeout) && (!automatic || !m.config.Settings.AutoConnect) {
			m.suppressed[device.Serial] = true
			m.state = "approval_required"
			m.message = errPhoneStartupTimeout.Error()
			return
		}
		if err != nil {
			m.attempts[device.Serial]++
			seconds := 1 << min(m.attempts[device.Serial]-1, 4)
			m.retry[device.Serial] = time.Now().Add(time.Duration(seconds) * time.Second)
			m.state = "reconnecting"
			m.message = msgConnectionInterrupted
			if errors.Is(err, errPhoneStartupTimeout) {
				m.message = msgPhoneDidNotConnectIfPrompted
			}
			if expected == "" {
				m.state = "error"
				m.message = err.Error()
			}
			if automatic && errors.Is(err, adb.ErrForceStopped) {
				m.suppressed[device.Serial] = true
				m.state = "approval_required"
				m.message = err.Error()
			}
		}
	}()
}
func (m *Manager) runSession(ctx context.Context, s *session, expected string, remember, automatic bool, settings Settings, startupTimeout time.Duration) error {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return errors.New(msgCouldNotOpenLocalEndpoint)
	}
	// Keep the port bound for as long as the phone's mapping may lead to it, so
	// that no other PC program can take it over. This runs after lease.Close.
	defer listener.Close()
	nonce := make([]byte, 32)
	if _, err = rand.Read(nonce); err != nil {
		return errors.New(msgCouldNotGenerateSecureSession)
	}
	// The phone gets IPv6 only when the user allows it and the PC has it, and the
	// relay forwards it only when the phone was offered it.
	ipv6 := settings.AllowIPv6 && m.hasIPv6()
	provision := adb.Provision{IPv6: ipv6, MTU: relay.MTU, Port: listener.Addr().(*net.TCPAddr).Port, Pin: m.host.Pin, Nonce: hex.EncodeToString(nonce), DNS: settings.DNS, Background: automatic, AttachID: m.bootID + ":" + s.device.Transport}
	lease, err := m.backend.Prepare(ctx, s.device, provision, automatic)
	if err != nil {
		return err
	}
	defer lease.Close()
	startup, cancelStartup := context.WithTimeout(ctx, startupTimeout)
	defer cancelStartup()
	stopWaiting := context.AfterFunc(startup, func() { listener.(*net.TCPListener).SetDeadline(time.Now()) })
	defer stopWaiting()
	m.mu.Lock()
	if m.active == s && ctx.Err() == nil {
		m.state = "waiting_for_phone"
		m.message = msgApproveVPNOnPhone
	}
	m.mu.Unlock()
	// Re-read the PC's addresses during the session so adapters that appear
	// later (VPN, WSL, Docker) stay unreachable from the phone.
	hosts := relay.NewHostAddressCache(ctx, time.Second)
	policy := relay.Policy{AllowLAN: settings.AllowLAN, IsHostAddress: hosts.Contains, IPv6: ipv6, IsHostSite: hosts.ContainsSite, DiagnosticPorts: m.diagnosticPorts}
	// Any phone app can reach the listener, so peers authenticate concurrently
	// and a stalled one cannot hold up the phone. m.mu guards pending, winner
	// and result while peers run.
	var (
		peers   sync.WaitGroup
		pending []*pendingPeer // Unauthenticated peers, oldest first.
		winner  *pendingPeer
		result  error
	)
	for {
		var conn net.Conn
		conn, err = listener.Accept()
		m.mu.Lock()
		if err != nil || startup.Err() != nil {
			if conn != nil {
				conn.Close()
			}
			for _, peer := range pending {
				if peer != winner {
					peer.Close()
				}
			}
			pending = nil
			authenticated := winner != nil
			m.mu.Unlock()
			// The tunnel is already running and does not need the mapping any more.
			if authenticated && lease.ReleaseMapping() {
				listener.Close()
			}
			break
		}
		if len(pending) == maxPendingPeers {
			// The phone speaks first, so drop the oldest silent peer if there is one.
			oldest := max(0, slices.IndexFunc(pending, func(peer *pendingPeer) bool { return !peer.spoke.Load() }))
			pending[oldest].Close()
			pending = slices.Delete(pending, oldest, oldest+1)
		}
		peer := &pendingPeer{Conn: conn}
		pending = append(pending, peer)
		m.mu.Unlock()
		peers.Go(func() {
			err := securetunnel.Serve(ctx, peer, m.host, expected, nonce, &s.metrics, policy, func(pin string) error {
				m.mu.Lock()
				defer m.mu.Unlock()
				// A winner ends startup under this lock, so no second peer gets past here.
				if startup.Err() != nil || m.active != s || !slices.Contains(pending, peer) {
					return context.Canceled
				}
				winner = peer
				cancelStartup() // Stop accepting; the loop closes the other peers.
				if expected == "" && remember {
					copyConfig := m.config
					copyConfig.Trusted = append(append([]Trusted{}, m.config.Trusted...), Trusted{Serial: s.device.Serial, Model: s.device.Model, Pin: pin, PairedAt: time.Now().UTC()})
					if err := m.save(copyConfig); err != nil {
						return errors.New(msgCouldNotSavePairingSecurely)
					}
					m.config = copyConfig
				}
				s.connected = true
				s.started = time.Now()
				m.attempts[s.device.Serial] = 0
				m.state = "connected"
				m.message = msgPhoneUsingPCInternet
				return nil
			})
			m.mu.Lock()
			defer m.mu.Unlock()
			pending = slices.DeleteFunc(pending, func(other *pendingPeer) bool { return other == peer })
			if peer == winner {
				result = err
			} else if errors.Is(err, securetunnel.ErrIdentityChanged) && startup.Err() == nil {
				result = err
				cancelStartup()
			}
		})
	}
	peers.Wait()
	if winner != nil || result != nil {
		return result
	}
	if startup.Err() == context.DeadlineExceeded {
		return errPhoneStartupTimeout
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}
func (m *Manager) Disconnect() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.phoneSwitching {
		return
	}
	m.resumeSerial = ""
	if m.active != nil {
		m.suppressed[m.active.device.Serial] = true
		m.active.cancel()
	}
	m.state = "disconnected"
	m.message = msgDisconnected
}
func (m *Manager) Forget(serial string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.phoneSwitching {
		return errors.New("wait for the USB mode to finish switching")
	}
	if m.isSharing(serial) {
		if !m.devicesListed {
			return errors.New("wait for ADB to list connected phones before forgetting this phone")
		}
		// Any attached state counts: an offline or unauthorized phone can still be
		// in tethering mode. Unplugging it resets the mode.
		if slices.ContainsFunc(m.devices, func(d adb.Device) bool { return d.Serial == serial }) {
			return errors.New("choose Use PC internet or unplug the phone before forgetting it")
		}
	}
	next := m.config
	next.PhoneShares = maps.Clone(m.config.PhoneShares)
	delete(next.PhoneShares, serial)
	next.Trusted = nil
	for _, t := range m.config.Trusted {
		if t.Serial != serial {
			next.Trusted = append(next.Trusted, t)
		}
	}
	if err := m.save(next); err != nil {
		return errors.New("could not update the protected pairing store")
	}
	m.config = next
	delete(m.sharingMessages, serial)
	if m.resumeSerial == serial {
		m.resumeSerial = ""
	}
	m.suppressed[serial] = true
	if m.active != nil && m.active.device.Serial == serial {
		m.active.cancel()
	}
	return nil
}
func (m *Manager) SetSettings(settings Settings) error {
	if settings.ADBPath != "" {
		if !filepath.IsAbs(settings.ADBPath) || !strings.EqualFold(filepath.Base(settings.ADBPath), "adb.exe") {
			return errors.New("choose an absolute path to adb.exe")
		}
		if info, err := os.Stat(settings.ADBPath); err != nil || info.IsDir() {
			return errors.New("the selected adb.exe was not found")
		}
	}

	// The relay decides per destination and port, so a DNS setting is usable
	// exactly where the relay would forward the phone's DNS traffic to it.
	address, err := netip.ParseAddr(settings.DNS)
	policy := relay.Policy{AllowLAN: settings.AllowLAN}
	if err != nil || !address.Is4() || !policy.AllowsDNS(address) {
		return errors.New("enter an allowed IPv4 DNS server")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	next := m.config
	next.Settings = settings
	if err := m.save(next); err != nil {
		return errors.New("could not save settings securely")
	}
	m.config = next
	return nil
}
func (m *Manager) Snapshot() Snapshot {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := Snapshot{State: m.state, Message: m.message, Settings: m.config.Settings, Trusted: append([]Trusted{}, m.config.Trusted...), HostPin: m.host.Pin, Devices: []Device{}, PhoneSwitching: m.phoneSwitching}
	if m.phoneSwitching {
		out.State = "switching"
		out.Message = m.phoneSwitchMessage
	}
	for _, d := range m.devices {
		t := m.trust(d.Serial)
		device := Device{Device: d, Trusted: t.Pin != "", Pin: t.Pin}
		if d.State == "device" && m.isSharing(d.Serial) {
			device.PhoneSharingMessage = m.sharingMessages[d.Serial]
			if device.PhoneSharingMessage == "" {
				device.PhoneSharingMessage = msgCheckingPhoneShare
			}
			device.Traffic = m.phoneTrafficSnapshot(d.Serial)
		}
		out.Devices = append(out.Devices, device)
	}
	// The connected phone leads both lists. A phone that is still connecting keeps
	// its place, so repeated attempts do not move entries around.
	connected := ""
	if m.active != nil && m.active.connected {
		connected = m.active.device.Serial
	}
	sort.Slice(out.Devices, func(i, j int) bool {
		a, b := out.Devices[i].Serial, out.Devices[j].Serial
		if (a == connected) != (b == connected) {
			return a == connected
		}
		return a < b
	})
	sort.SliceStable(out.Trusted, func(i, j int) bool {
		return out.Trusted[i].Serial == connected && out.Trusted[j].Serial != connected
	})
	if s := m.active; s != nil {
		out.Serial = s.device.Serial
		out.DownloadBytes = s.metrics.OutBytes.Load()
		out.UploadBytes = s.metrics.InBytes.Load()
		out.TCPQueueWaits = s.metrics.TCPQueueWaits.Load()
		out.TransportPackets = s.metrics.OutPackets.Load()
		out.TransportFlushes = s.metrics.TransportFlushes.Load()
		out.QueueRejections = s.metrics.QueueRejections.Load()
		out.ActiveFlows = s.metrics.ActiveFlows.Load()
		if s.connected {
			out.UptimeSeconds = int64(time.Since(s.started).Seconds())
		}
		now := time.Now()
		if elapsed := now.Sub(s.lastSample).Seconds(); elapsed >= .5 {
			s.downRate = float64(out.DownloadBytes-s.lastOut) * 8 / elapsed / 1e6
			s.upRate = float64(out.UploadBytes-s.lastIn) * 8 / elapsed / 1e6
			s.lastOut = out.DownloadBytes
			s.lastIn = out.UploadBytes
			s.lastSample = now
		}
		out.DownloadMbps = s.downRate
		out.UploadMbps = s.upRate
	}
	return out
}

// SetDiagnosticPorts enables only explicit local test servers before Run starts.
func (m *Manager) SetDiagnosticPorts(ports []uint16) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.ctx != nil {
		return
	}
	m.diagnosticPorts = map[uint16]bool{}
	for _, port := range ports {
		m.diagnosticPorts[port] = true
	}
}
