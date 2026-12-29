package manager

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/enesoglu/android-usb-reverse-tethering/internal/adb"
	"github.com/enesoglu/android-usb-reverse-tethering/internal/identity"
	"io"
	"maps"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeADB struct {
	mu             sync.Mutex
	devices        []adb.Device
	phone          identity.Identity
	calls, cleaned int
	skipPhone      bool
	prepareErr     error
	client         *tls.Conn
	usbState       string
	usbChanges     int
	usbChanged     chan struct{}
	applyUSB       <-chan struct{}
	lastCleaned    int
	beforePhone    func(adb.Provision) // Runs before the phone dials.
	prepared       func(adb.Provision)
	release        func() bool // Replaces the early mapping removal.
	closing        func()      // Runs when the session closes the lease.
	received, sent uint64
	trafficErr     error
	findErr        error
	finds          int
}

func (f *fakeADB) List(context.Context) ([]adb.Device, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]adb.Device{}, f.devices...), nil
}
func (f *fakeADB) USBState(context.Context, string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.usbState, nil
}
func (f *fakeADB) SetUSBFunction(ctx context.Context, serial, function string) error {
	f.mu.Lock()
	f.usbChanges++
	f.lastCleaned = f.cleaned
	signal, apply := f.usbChanged, f.applyUSB
	f.mu.Unlock()
	if signal != nil {
		close(signal)
	}
	if apply != nil {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-apply:
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.usbState = "adb"
	if function != "" {
		f.usbState = function + ",adb"
	}
	return errors.New("synthetic transport disconnected during USB switch")
}
func (f *fakeADB) TetherInternet(context.Context, string) (bool, bool) { return true, false }
func (f *fakeADB) TetherInterface(context.Context, string) (uint32, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.finds++
	return 7, f.findErr
}
func (f *fakeADB) InterfaceBytes(uint32) (uint64, uint64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.received, f.sent, f.trafficErr
}
func (f *fakeADB) traffic(received, sent uint64, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.received, f.sent, f.trafficErr = received, sent, err
}
func (f *fakeADB) Prepare(ctx context.Context, d adb.Device, p adb.Provision, automatic bool) (*adb.Lease, error) {
	f.mu.Lock()
	f.calls++
	phone, skipPhone, prepareErr, beforePhone := f.phone, f.skipPhone, f.prepareErr, f.beforePhone
	f.mu.Unlock()
	if prepareErr != nil {
		return nil, prepareErr
	}
	lease := &adb.Lease{
		ReleaseMapping: func() bool { return f.release == nil || f.release() },
		Close: func() {
			f.mu.Lock()
			f.cleaned++
			closing := f.closing
			f.mu.Unlock()
			if closing != nil {
				closing()
			}
		},
	}
	if f.prepared != nil {
		f.prepared(p)
	}
	if skipPhone {
		return lease, nil
	}
	go func() {
		if beforePhone != nil {
			beforePhone(p)
		}
		conn, err := dialPhone(p, phone)
		if err != nil {
			return
		}
		defer conn.Close()
		nonce, _ := hex.DecodeString(p.Nonce)
		conn.SetDeadline(time.Now().Add(2 * time.Second))
		if _, err := conn.Write(append([]byte("URV2"), nonce...)); err != nil {
			return
		}
		var accepted [4]byte
		if _, err := io.ReadFull(conn, accepted[:]); err != nil {
			return
		}
		conn.SetDeadline(time.Time{})
		f.mu.Lock()
		f.client = conn
		f.mu.Unlock()
		<-ctx.Done()
	}()
	return lease, nil
}

// phoneTLS is the TLS configuration of a phone provisioned with p.
func phoneTLS(p adb.Provision, phone identity.Identity) *tls.Config {
	config := &tls.Config{MinVersion: tls.VersionTLS13, MaxVersion: tls.VersionTLS13, Certificates: []tls.Certificate{phone.Certificate}, NextProtos: []string{"usb-relay/2"}, InsecureSkipVerify: true}
	config.VerifyPeerCertificate = func(raw [][]byte, _ [][]*x509.Certificate) error {
		cert, err := x509.ParseCertificate(raw[0])
		if err != nil || identity.Fingerprint(cert) != p.Pin {
			return errors.New("wrong host pin")
		}
		return nil
	}
	return config
}
func dialPhone(p adb.Provision, phone identity.Identity) (*tls.Conn, error) {
	return tls.DialWithDialer(&net.Dialer{Timeout: 4 * time.Second}, "tcp", "127.0.0.1:"+strconv.Itoa(p.Port), phoneTLS(p, phone))
}
func (f *fakeADB) set(devices ...adb.Device) { f.mu.Lock(); f.devices = devices; f.mu.Unlock() }
func (f *fakeADB) count() int                { f.mu.Lock(); defer f.mu.Unlock(); return f.calls }
func (f *fakeADB) userStop(t *testing.T) {
	t.Helper()
	// The manager can report connected before the peer receives its reply.
	var client *tls.Conn
	waitFor(t, func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		client = f.client
		return client != nil
	})
	if _, err := client.Write([]byte{0, 0, 1}); err != nil {
		t.Fatalf("phone could not send the disconnect frame: %v", err)
	}
}
func waitFor(t *testing.T, condition func() bool) {
	t.Helper()
	end := time.Now().Add(4 * time.Second)
	for time.Now().Before(end) {
		if condition() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("condition did not become true")
}
func fixture(t *testing.T, known bool) (*Manager, *fakeADB, context.Context) {
	t.Helper()
	host, _ := identity.New()
	phone, _ := identity.New()
	backend := &fakeADB{phone: phone, devices: []adb.Device{{Serial: "synthetic-phone", Model: "Synthetic Android", State: "device", Transport: "1"}}}
	config := DefaultConfig()
	if known {
		config.Trusted = []Trusted{{Serial: "synthetic-phone", Pin: phone.Pin, Model: "Synthetic Android"}}
	}
	m := New(backend, host, config, func(Config) error { return nil })
	m.hasIPv6 = func() bool { return false }
	ctx, cancel := context.WithCancel(context.Background())
	m.ctx = ctx
	t.Cleanup(func() { cancel(); m.shutdown.Wait() })
	return m, backend, ctx
}
func TestPhoneIsOfferedIPv6OnlyWhenAllowedAndAvailable(t *testing.T) {
	if DefaultConfig().Settings.AllowIPv6 {
		t.Error("IPv6 is allowed by default")
	}
	for _, test := range []struct{ allowed, available, want bool }{
		{false, false, false}, {false, true, false}, {true, false, false}, {true, true, true},
	} {
		m, f, ctx := fixture(t, true)
		m.config.Settings.AllowIPv6 = test.allowed
		m.hasIPv6 = func() bool { return test.available }
		_, provision, _ := startSession(t, m, f, ctx, f.phone.Pin)
		if provision.IPv6 != test.want {
			t.Errorf("%+v: phone was offered %v", test, provision.IPv6)
		}
		encoded, err := json.Marshal(provision)
		if err != nil || strings.Contains(string(encoded), `"ipv6"`) != test.want {
			t.Errorf("%+v: unexpected configuration fields (%v)", test, err)
		}
	}
}
func TestPhoneStartupTimeoutReleasesMapping(t *testing.T) {
	m, f, ctx := fixture(t, true)
	f.skipPhone = true
	if err := m.runSession(ctx, &session{device: f.devices[0]}, f.phone.Pin, true, false, m.config.Settings, 20*time.Millisecond); !errors.Is(err, errPhoneStartupTimeout) {
		t.Fatalf("got %v, want phone startup timeout", err)
	}
	if f.cleaned != 1 {
		t.Fatal("startup timeout did not release the mapping")
	}
}

func TestUnknownPhoneRequiresManualPairing(t *testing.T) {
	m, f, ctx := fixture(t, false)
	m.poll(ctx)
	if f.count() != 0 {
		t.Fatal("unknown phone auto-connected")
	}
	if err := m.Connect("synthetic-phone", true); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return m.Snapshot().State == "connected" })
	snapshot := m.Snapshot()
	if len(snapshot.Trusted) != 1 || snapshot.Trusted[0].Pin != f.phone.Pin {
		t.Fatal("authenticated phone was not remembered")
	}
}
func TestManualStopStaysStoppedUntilReattach(t *testing.T) {
	m, f, ctx := fixture(t, true)
	m.poll(ctx)
	waitFor(t, func() bool { return m.Snapshot().State == "connected" })
	m.Disconnect()
	waitFor(t, func() bool { return m.Snapshot().Serial == "" })
	m.poll(ctx)
	if f.count() != 1 {
		t.Fatal("manual disconnect immediately reconnected")
	}
	f.set()
	m.poll(ctx)
	f.set(adb.Device{Serial: "synthetic-phone", Model: "Synthetic", State: "device", Transport: "2"})
	m.poll(ctx)
	waitFor(t, func() bool { return f.count() == 2 && m.Snapshot().State == "connected" })
}
func TestDuplicateTransportsNeverConnectUntilADBReportsOne(t *testing.T) {
	m, f, ctx := fixture(t, true)
	phone := adb.Device{Serial: "synthetic-phone", Model: "Synthetic Android", State: "device", Transport: "1"}
	twin := phone
	twin.Transport = "2"
	// The same two-transport list repeats poll after poll; it must not look
	// like a re-enumeration that keeps cancelling the session.
	f.set(phone, twin)
	m.poll(ctx)
	m.poll(ctx)
	m.poll(ctx)
	if f.count() != 0 {
		t.Fatal("ambiguous serial was connected automatically")
	}
	if err := m.Connect("synthetic-phone", true); !errors.Is(err, errDuplicateSerial) {
		t.Fatalf("connect error = %v, want a duplicate-serial refusal", err)
	}
	if f.count() != 0 {
		t.Fatal("ambiguous serial was connected by hand")
	}
	// ADB reporting the serial on a single transport again resolves the ambiguity.
	f.set(adb.Device{Serial: "synthetic-phone", Model: "Synthetic Android", State: "device", Transport: "3"})
	m.poll(ctx)
	m.poll(ctx)
	waitFor(t, func() bool { return m.Snapshot().State == "connected" })
	if f.count() != 1 {
		t.Fatal("resolved serial did not reconnect")
	}
}
func TestDuplicateThatResolvesAutoConnectsOnTheSamePoll(t *testing.T) {
	m, f, ctx := fixture(t, true)
	phone := adb.Device{Serial: "synthetic-phone", Model: "Synthetic Android", State: "device", Transport: "1"}
	twin := phone
	twin.Transport = "2"
	f.set(phone, twin)
	m.poll(ctx)
	if m.Snapshot().Serial != "" {
		t.Fatal("ambiguous serial was connected automatically")
	}
	f.set(adb.Device{Serial: "synthetic-phone", Model: "Synthetic Android", State: "device", Transport: "3"})
	m.poll(ctx)
	if m.Snapshot().Serial != "synthetic-phone" {
		t.Fatal("the poll that resolved the ambiguity did not connect the phone")
	}
}
func TestAmbiguousResumePhoneDoesNotBlockOtherTrustedPhones(t *testing.T) {
	m, f, ctx := fixture(t, true)
	m.config.Trusted = append(m.config.Trusted, Trusted{Serial: "other-phone", Pin: f.phone.Pin})
	phone := adb.Device{Serial: "synthetic-phone", Model: "Synthetic Android", State: "device", Transport: "1"}
	twin := phone
	twin.Transport = "2"
	f.set(phone, twin, adb.Device{Serial: "other-phone", Model: "Other Android", State: "device", Transport: "3"})
	m.resumeSerial = "synthetic-phone"
	m.resumeUntil = time.Now().Add(30 * time.Second)
	m.poll(ctx)
	if m.Snapshot().Serial != "other-phone" {
		t.Fatal("ambiguous resume phone kept blocking another trusted phone")
	}
}
func TestSessionEndsWithItsTransportBehindADuplicate(t *testing.T) {
	m, f, ctx := fixture(t, true)
	m.poll(ctx)
	waitFor(t, func() bool { return m.Snapshot().State == "connected" })
	phone := adb.Device{Serial: "synthetic-phone", Model: "Synthetic Android", State: "device", Transport: "1"}
	twin := phone
	twin.Transport = "2"
	f.set(phone, twin)
	m.poll(ctx)
	if m.Snapshot().Serial != "synthetic-phone" {
		t.Fatal("a duplicate transport cancelled the live session")
	}
	f.set(twin) // The transport the session owns is unplugged.
	m.poll(ctx)
	waitFor(t, func() bool { return m.Snapshot().Serial == "" })
	// The serial is unambiguous again, so the phone reconnects.
	time.Sleep(1100 * time.Millisecond)
	m.poll(ctx)
	waitFor(t, func() bool { return m.Snapshot().State == "connected" })
}
func TestStaleTwinTransportDoesNotEndTheLiveSession(t *testing.T) {
	m, f, ctx := fixture(t, true)
	m.poll(ctx)
	waitFor(t, func() bool { return m.Snapshot().State == "connected" })
	live := adb.Device{Serial: "synthetic-phone", Model: "Synthetic Android", State: "device", Transport: "1"}
	stale := live
	stale.Transport = "2"
	stale.State = "offline"
	f.set(live, stale) // ADB lists the dead twin after the live transport.
	m.poll(ctx)
	if s := m.Snapshot(); s.Serial != "synthetic-phone" || s.State != "connected" {
		t.Fatalf("stale twin ended the session: state=%s serial=%s", s.State, s.Serial)
	}
}
func TestPhoneDisconnectSuppressesReconnect(t *testing.T) {
	m, f, ctx := fixture(t, true)
	m.poll(ctx)
	waitFor(t, func() bool { return m.Snapshot().State == "connected" })
	f.userStop(t)
	waitFor(t, func() bool { return m.Snapshot().Serial == "" })
	m.poll(ctx)
	if f.count() != 1 {
		t.Fatal("phone stop was ignored")
	}
}
func TestChangedIdentityFailsClosed(t *testing.T) {
	m, f, ctx := fixture(t, true)
	other, _ := identity.New()
	f.phone = other
	m.poll(ctx)
	waitFor(t, func() bool { return m.Snapshot().State == "security_error" })
	m.poll(ctx)
	if f.count() != 1 {
		t.Fatal("changed identity was retried automatically")
	}
	if m.Snapshot().Trusted[0].Pin == other.Pin {
		t.Fatal("changed identity silently trusted")
	}
}
func TestForceStoppedAppSuppressesAutomaticReconnect(t *testing.T) {
	m, f, ctx := fixture(t, true)
	f.prepareErr = adb.ErrForceStopped
	m.poll(ctx)
	waitFor(t, func() bool { return m.Snapshot().State == "approval_required" })
	if got := m.Snapshot().Message; got != adb.ErrForceStopped.Error() {
		t.Fatalf("message = %q, want %q", got, adb.ErrForceStopped.Error())
	}
	m.mu.Lock()
	m.retry["synthetic-phone"] = time.Time{}
	m.mu.Unlock()
	m.poll(ctx)
	// start sets "connecting" before its goroutine runs, so this check needs no wait.
	if got := m.Snapshot().State; got != "approval_required" {
		t.Fatalf("force-stopped app was retried automatically: state %q", got)
	}
}
func TestSharedAddressDNSNeedsLAN(t *testing.T) {
	m, _, _ := fixture(t, false)
	next := m.Snapshot().Settings
	next.DNS, next.AllowLAN = "100.100.100.100", false
	if m.SetSettings(next) == nil {
		t.Fatal("DNS in 100.64.0.0/10 accepted while the relay would block it")
	}
	next.AllowLAN = true
	if err := m.SetSettings(next); err != nil {
		t.Fatalf("DNS in 100.64.0.0/10 refused with Allow LAN: %v", err)
	}
}
func TestReservedDNSAddressIsRefusedEvenWithLAN(t *testing.T) {
	m, _, _ := fixture(t, false)
	before := m.Snapshot().Settings
	next := before
	next.DNS, next.AllowLAN = "10.0.2.2", true
	if m.SetSettings(next) == nil {
		t.Fatal("DNS address reserved for diagnostic ports was accepted with Allow LAN")
	}
	if m.Snapshot().Settings != before {
		t.Fatal("refused DNS setting replaced the saved resolver")
	}
}
func TestFailedSettingsSavePreservesConfiguration(t *testing.T) {
	m, _, _ := fixture(t, false)
	before := m.Snapshot().Settings
	m.save = func(Config) error { return errors.New("synthetic write failure") }
	next := before
	next.DNS = "9.9.9.9"
	next.StartMinimized = true
	if m.SetSettings(next) == nil {
		t.Fatal("save failure ignored")
	}
	if m.Snapshot().Settings != before {
		t.Fatal("failed write changed settings")
	}
}
func TestForgetRevokesActivePhone(t *testing.T) {
	m, f, ctx := fixture(t, true)
	m.poll(ctx)
	waitFor(t, func() bool { return m.Snapshot().State == "connected" })
	if err := m.Forget("synthetic-phone"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return m.Snapshot().Serial == "" })
	m.poll(ctx)
	if f.count() != 1 || len(m.Snapshot().Trusted) != 0 {
		t.Fatal("forgotten phone reconnected")
	}
}
func TestUnapprovedDebuggingNeverAutoconnects(t *testing.T) {
	m, f, ctx := fixture(t, true)
	f.set(adb.Device{Serial: "synthetic-phone", State: "unauthorized"})
	m.poll(ctx)
	if f.count() != 0 {
		t.Fatal("unauthorized phone connected")
	}
}

func TestAutoConnectCanBeDisabled(t *testing.T) {
	m, f, ctx := fixture(t, true)
	m.config.Settings.AutoConnect = false
	m.poll(ctx)
	if f.count() != 0 {
		t.Fatal("auto-connect disabled setting ignored")
	}
}
func TestPairingIsNotSavedBeforeSuccessfulStoreWrite(t *testing.T) {
	m, f, ctx := fixture(t, false)
	m.poll(ctx)
	m.save = func(Config) error { return errors.New("synthetic storage failure") }
	if err := m.Connect("synthetic-phone", true); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return m.Snapshot().State == "error" })
	if len(m.Snapshot().Trusted) != 0 {
		t.Fatal("failed pairing was trusted")
	}
	if f.count() != 1 {
		t.Fatal("unexpected retries")
	}
}
func TestClosedManagerRejectsNewConnection(t *testing.T) {
	m, _, _ := fixture(t, true)
	m.closed = true
	if m.Connect("synthetic-phone", true) == nil {
		t.Fatal("shutdown manager accepted new work")
	}
}

func TestStartMinimizedPersistsAcrossManagerRestart(t *testing.T) {
	m, _, _ := fixture(t, false)
	var saved []byte
	m.save = func(config Config) (err error) {
		saved, err = json.Marshal(config)
		return err
	}
	for _, enabled := range []bool{true, false} {
		next := m.Snapshot().Settings
		next.StartMinimized = enabled
		if err := m.SetSettings(next); err != nil {
			t.Fatal(err)
		}
		restored := DefaultConfig()
		if err := json.Unmarshal(saved, &restored); err != nil {
			t.Fatal(err)
		}
		restarted := New(m.backend, m.host, restored, m.save)
		if restarted.Snapshot().Settings.StartMinimized != enabled {
			t.Fatal("startup preference lost after restart")
		}
	}
	legacy := DefaultConfig()
	if err := json.Unmarshal([]byte(`{"settings":{"startWithWindows":true}}`), &legacy); err != nil {
		t.Fatal(err)
	}
	if legacy.Settings.StartMinimized {
		t.Fatal("legacy config should show the window by default")
	}
}

func TestPhoneSharingWaitsForTunnelCleanupAndBlocksReconnect(t *testing.T) {
	m, f, ctx := fixture(t, true)
	m.poll(ctx)
	waitFor(t, func() bool { return m.Snapshot().State == "connected" })
	started := make(chan struct{})
	apply := make(chan struct{})
	f.mu.Lock()
	f.usbState = "mtp,adb"
	f.usbChanged = started
	f.applyUSB = apply
	f.mu.Unlock()
	if err := m.UsePhoneInternet("synthetic-phone"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(4 * time.Second):
		t.Fatal("USB switch did not start")
	}
	f.mu.Lock()
	cleaned := f.lastCleaned
	f.usbChanged = nil
	f.mu.Unlock()
	if cleaned != 1 {
		t.Fatal("USB switch started before the reverse mapping was cleaned up")
	}
	f.set()
	m.poll(ctx)
	f.set(adb.Device{Serial: "synthetic-phone", State: "device", Transport: "2"})
	m.poll(ctx)
	if f.count() != 1 {
		t.Fatal("USB re-enumeration restarted the reverse tunnel during the switch")
	}
	close(apply)
	waitFor(t, func() bool { s := m.Snapshot(); return showsPhoneSharing(s, "synthetic-phone") && !s.PhoneSwitching })
	m.poll(ctx)
	if f.count() != 1 || m.Connect("synthetic-phone", true) == nil {
		t.Fatal("reverse tunneling resumed while the phone was sharing")
	}
	settings := m.Snapshot().Settings
	settings.AutoConnect = false
	if err := m.SetSettings(settings); err != nil {
		t.Fatal(err)
	}
	if err := m.UsePCInternet("synthetic-phone"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { s := m.Snapshot(); return !showsPhoneSharing(s, "synthetic-phone") && !s.PhoneSwitching })
	m.poll(ctx)
	waitFor(t, func() bool { return m.Snapshot().State == "connected" && f.count() == 2 })
	state, _ := f.USBState(ctx, "synthetic-phone")
	if state != "mtp,adb" {
		t.Fatalf("original USB function was not restored: %s", state)
	}
}

func TestReverseResumeRetainsSelectionAcrossUSBGap(t *testing.T) {
	m, backend, ctx := fixture(t, true)
	m.config.Settings.AutoConnect = false
	m.config.PhoneShares = map[string]string{"synthetic-phone": "mtp"}
	backend.usbState = "rndis,adb"
	m.poll(ctx)

	if err := m.UsePCInternet("synthetic-phone"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool {
		snapshot := m.Snapshot()
		return !showsPhoneSharing(snapshot, "synthetic-phone") && !snapshot.PhoneSwitching
	})
	if m.resumeSerial != "synthetic-phone" {
		t.Fatal("explicit direction change did not schedule a reverse connection")
	}

	backend.set()
	m.poll(ctx)
	backend.set(adb.Device{Serial: "synthetic-phone", State: "device", Transport: "2"})
	m.poll(ctx)

	if snapshot := m.Snapshot(); snapshot.Serial != "synthetic-phone" {
		t.Fatalf("explicit reverse connection was lost across enumeration: state=%s", snapshot.State)
	}
}

func TestSharingStateFollowsPhoneAcrossDetachAndRestart(t *testing.T) {
	m, f, ctx := fixture(t, true)
	saved, err := json.Marshal(Config{
		Settings: m.config.Settings,
		Trusted:  m.config.Trusted,
		PhoneSharing: &phoneSharing{
			Serial: "synthetic-phone",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	var config Config
	if err := json.Unmarshal(saved, &config); err != nil {
		t.Fatal(err)
	}
	restarted := New(f, m.host, config, m.save)
	ctx, cancel := context.WithCancel(ctx)
	restarted.ctx = ctx
	t.Cleanup(func() { cancel(); restarted.shutdown.Wait() })
	f.mu.Lock()
	f.usbState = "rndis,adb"
	f.mu.Unlock()
	restarted.poll(ctx)
	if !showsPhoneSharing(restarted.Snapshot(), "synthetic-phone") || f.count() != 0 {
		t.Fatal("a restart bypassed the phone sharing marker")
	}
	f.set()
	restarted.poll(ctx)
	if showsPhoneSharing(restarted.Snapshot(), "synthetic-phone") {
		t.Fatal("a disconnected phone still appeared to be sharing")
	}
	f.mu.Lock()
	f.usbState = "adb"
	f.mu.Unlock()
	f.set(adb.Device{Serial: "synthetic-phone", State: "device", Transport: "2"})
	restarted.poll(ctx)
	waitFor(t, func() bool {
		state, _ := f.USBState(ctx, "synthetic-phone")
		return !restarted.Snapshot().PhoneSwitching && state == "rndis,adb"
	})
	if f.count() != 0 {
		t.Fatal("reverse tunneling started for a phone returning in sharing mode")
	}

	f.mu.Lock()
	f.usbState = "adb"
	f.mu.Unlock()
	restarted.poll(ctx)
	waitFor(t, func() bool { return restarted.Snapshot().State == "connected" })
}

func showsPhoneSharing(snapshot Snapshot, serial string) bool {
	for _, device := range snapshot.Devices {
		if device.Serial == serial {
			return device.PhoneSharingMessage != ""
		}
	}
	return false
}

func TestAbsentSharingPhoneDoesNotBlockAnotherPhone(t *testing.T) {
	base, backend, ctx := fixture(t, true)
	config := base.config
	config.Settings.AutoConnect = false
	config.PhoneSharing = &phoneSharing{Serial: "previous-phone"}
	m := New(backend, base.host, config, base.save)
	ctx, cancel := context.WithCancel(ctx)
	m.ctx = ctx
	t.Cleanup(func() { cancel(); m.shutdown.Wait() })

	m.poll(ctx)
	if err := m.Connect("synthetic-phone", true); err != nil {
		t.Fatalf("the attached phone could not connect: %v", err)
	}
}

func TestSwitchingOnePhoneKeepsOtherPhoneSharingPreference(t *testing.T) {
	m, backend, ctx := fixture(t, true)
	m.config.Settings.AutoConnect = false
	m.config.PhoneShares = map[string]string{"previous-phone": "mtp"}
	backend.usbState = "adb"
	m.poll(ctx)

	if err := m.UsePhoneInternet("synthetic-phone"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool {
		snapshot := m.Snapshot()
		return showsPhoneSharing(snapshot, "synthetic-phone") && !snapshot.PhoneSwitching
	})
	if err := m.UsePCInternet("previous-phone"); err == nil {
		t.Fatal("changed the USB mode of a disconnected phone")
	}
	if err := m.UsePCInternet("synthetic-phone"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool {
		snapshot := m.Snapshot()
		return !showsPhoneSharing(snapshot, "synthetic-phone") && !snapshot.PhoneSwitching
	})
	m.mu.Lock()
	defer m.mu.Unlock()
	if restore := m.config.PhoneShares["previous-phone"]; restore != "mtp" {
		t.Fatalf("the other phone's restore mode changed to %q", restore)
	}
}

func TestSnapshotListsActivePhoneFirst(t *testing.T) {
	m, backend, ctx := fixture(t, true)
	active := backend.devices[0]
	backend.set(adb.Device{Serial: "b-phone", State: "device", Transport: "2"}, active, adb.Device{Serial: "a-phone", State: "device", Transport: "3"})
	// Pairing order differs from serial order, so the test also covers that it is kept.
	m.config.Trusted = append([]Trusted{{Serial: "z-paired", Pin: "z"}, {Serial: "c-paired", Pin: "c"}}, m.config.Trusted...)
	check := func(wantDevices, wantTrusted []string) {
		t.Helper()
		snapshot := m.Snapshot()
		var devices, trusted []string
		for _, d := range snapshot.Devices {
			devices = append(devices, d.Serial)
		}
		for _, p := range snapshot.Trusted {
			trusted = append(trusted, p.Serial)
		}
		if !slices.Equal(devices, wantDevices) {
			t.Errorf("devices = %v, want %v", devices, wantDevices)
		}
		if !slices.Equal(trusted, wantTrusted) {
			t.Errorf("trusted = %v, want %v", trusted, wantTrusted)
		}
	}
	m.poll(ctx)
	waitFor(t, func() bool { return m.Snapshot().State == "connected" })
	check([]string{"synthetic-phone", "a-phone", "b-phone"}, []string{"synthetic-phone", "z-paired", "c-paired"})
	// Connection attempts must not reorder the lists on every retry.
	m.mu.Lock()
	m.active.connected = false
	m.mu.Unlock()
	check([]string{"a-phone", "b-phone", "synthetic-phone"}, []string{"z-paired", "c-paired", "synthetic-phone"})
	m.Disconnect()
	waitFor(t, func() bool { return m.Snapshot().Serial == "" })
	check([]string{"a-phone", "b-phone", "synthetic-phone"}, []string{"z-paired", "c-paired", "synthetic-phone"})
}

func TestForgetAbsentSharingPhoneStaysForgottenAfterReattach(t *testing.T) {
	m, f, ctx := fixture(t, true)
	m.config.Trusted = append(m.config.Trusted, Trusted{Serial: "other-phone", Pin: "other-pin"})
	m.config.PhoneShares = map[string]string{"synthetic-phone": "mtp", "other-phone": "ptp"}
	f.usbState = "rndis,adb"
	m.poll(ctx)
	f.set()
	m.poll(ctx)
	var saves []Config
	m.save = func(config Config) error { saves = append(saves, config); return nil }

	if err := m.Forget("synthetic-phone"); err != nil {
		t.Fatalf("could not forget a disconnected sharing phone: %v", err)
	}
	if len(saves) != 1 {
		t.Fatalf("pairing and sharing mode took %d saves", len(saves))
	}
	for _, config := range []Config{saves[0], m.config} {
		if len(config.Trusted) != 1 || config.Trusted[0].Serial != "other-phone" || !maps.Equal(config.PhoneShares, map[string]string{"other-phone": "ptp"}) {
			t.Fatalf("unexpected records after forgetting: %+v %v", config.Trusted, config.PhoneShares)
		}
	}

	// Unplugging resets the USB mode, which made a remembered phone resume sharing.
	for transport, state := range map[string]string{"2": "adb", "3": "rndis,adb"} {
		f.mu.Lock()
		f.usbState = state
		f.mu.Unlock()
		f.set(adb.Device{Serial: "synthetic-phone", State: "device", Transport: transport})
		m.poll(ctx)
		m.poll(ctx)
		snapshot := m.Snapshot()
		if f.count() != 0 || snapshot.PhoneSwitching || showsPhoneSharing(snapshot, "synthetic-phone") || len(saves) != 1 {
			t.Fatalf("forgotten phone resumed after returning in %q mode", state)
		}
	}
}

func TestForgetRefusesSharingPhoneThatMayBeAttached(t *testing.T) {
	for _, state := range []string{"device", "unauthorized", "offline", "not listed yet"} {
		t.Run(state, func(t *testing.T) {
			m, f, ctx := fixture(t, true)
			m.config.PhoneShares = map[string]string{"synthetic-phone": "mtp"}
			f.usbState = "rndis,adb"
			if state != "not listed yet" {
				f.set(adb.Device{Serial: "synthetic-phone", State: state, Transport: "1"})
				m.poll(ctx)
			}
			if m.Forget("synthetic-phone") == nil {
				t.Fatal("forgot a phone that may still be in USB tethering mode")
			}
			if m.trust("synthetic-phone").Pin == "" || !m.isSharing("synthetic-phone") {
				t.Fatal("refused request changed the saved records")
			}
		})
	}
}

func TestFailedForgetKeepsSharingPhoneRecords(t *testing.T) {
	m, f, ctx := fixture(t, true)
	m.config.PhoneShares = map[string]string{"synthetic-phone": "mtp"}
	f.set()
	m.poll(ctx)
	attempted := false
	m.save = func(Config) error { attempted = true; return errors.New("synthetic write failure") }
	if m.Forget("synthetic-phone") == nil || !attempted {
		t.Fatal("save failure was not reported")
	}
	if m.trust("synthetic-phone").Pin == "" || m.config.PhoneShares["synthetic-phone"] != "mtp" {
		t.Fatal("failed write changed the saved records")
	}
}
