package manager

import (
	"context"
	"errors"
	"math"
	"testing"
	"time"

	"github.com/enesoglu/android-usb-reverse-tethering/internal/adb"
)

func sharingFixture(t *testing.T) (*Manager, *fakeADB, context.Context) {
	t.Helper()
	m, f, ctx := fixture(t, true)
	m.config.Settings.AutoConnect = false
	m.config.PhoneShares = map[string]string{"synthetic-phone": "mtp"}
	f.usbState = "rndis,adb"
	return m, f, ctx
}

func trafficOf(m *Manager) *Traffic {
	for _, device := range m.Snapshot().Devices {
		if device.Serial == "synthetic-phone" {
			return device.Traffic
		}
	}
	return nil
}

// ageSample moves the last sample back so rates do not depend on test timing.
func ageSample(m *Manager, age time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.phoneTraffic["synthetic-phone"].sampled = time.Now().Add(-age)
}

func TestPhoneTrafficCountsFromFirstSample(t *testing.T) {
	m, f, ctx := sharingFixture(t)
	f.traffic(5_000_000, 1_000_000, nil)
	m.poll(ctx)
	if got := trafficOf(m); got != nil {
		t.Fatalf("reported a speed before it was measured: %+v", got)
	}
	ageSample(m, 2*time.Second)
	f.traffic(7_500_000, 1_250_000, nil)
	m.poll(ctx)
	got := trafficOf(m)
	if got == nil || got.DownloadBytes != 2_500_000 || got.UploadBytes != 250_000 {
		t.Fatalf("traffic = %+v", got)
	}
	if math.Abs(got.DownloadMbps-10) > 1 || math.Abs(got.UploadMbps-1) > .1 {
		t.Fatalf("rates = %.2f down, %.2f up; want about 10 and 1", got.DownloadMbps, got.UploadMbps)
	}
	if f.finds != 1 {
		t.Fatalf("looked up the adapter %d times, want 1", f.finds)
	}
}

func TestPhoneTrafficIsAbsentWhenUnreadable(t *testing.T) {
	m, f, ctx := sharingFixture(t)
	f.findErr = errors.New("no adapter")
	m.poll(ctx)
	m.poll(ctx)
	if got := trafficOf(m); got != nil || f.finds != 2 {
		t.Fatalf("traffic = %+v after %d lookups", got, f.finds)
	}
	f.findErr = nil
	m.poll(ctx)
	m.poll(ctx)
	if trafficOf(m) == nil {
		t.Fatal("traffic did not recover once the adapter appeared")
	}
	f.traffic(0, 0, errors.New("adapter removed"))
	m.poll(ctx)
	if got := trafficOf(m); got != nil {
		t.Fatalf("kept stale traffic after the adapter disappeared: %+v", got)
	}
}

func TestPhoneTrafficRestartsWhenCountersReset(t *testing.T) {
	m, f, ctx := sharingFixture(t)
	f.traffic(9000, 9000, nil)
	m.poll(ctx)
	m.poll(ctx)
	f.traffic(100, 100, nil)
	m.poll(ctx)
	if got := trafficOf(m); got != nil {
		t.Fatalf("counter reset was reported as traffic: %+v", got)
	}
	f.traffic(300, 200, nil)
	m.poll(ctx)
	if got := trafficOf(m); got == nil || got.DownloadBytes != 200 || got.UploadBytes != 100 {
		t.Fatalf("traffic after reset = %+v", got)
	}
}

func TestAmbiguousSharingPhoneIsNotSampled(t *testing.T) {
	m, f, ctx := sharingFixture(t)
	f.traffic(5_000_000, 1_000_000, nil)
	m.poll(ctx)
	ageSample(m, 2*time.Second)
	f.traffic(7_500_000, 1_250_000, nil)
	m.poll(ctx)
	phone := adb.Device{Serial: "synthetic-phone", State: "device", Transport: "1"}
	twin := phone
	twin.Transport = "2"
	f.set(phone, twin)
	f.traffic(10_000_000, 1_500_000, nil)
	m.poll(ctx)
	// A serial ADB lists twice used to be sampled twice per poll, with the
	// second pass reporting the same bytes as a fresh rate. A serial that
	// cannot be traced to one phone is not sampled at all.
	if got := trafficOf(m); got != nil {
		t.Fatalf("sampled a serial listed on two transports: %+v", got)
	}
}

func TestPhoneTrafficRestartsAfterReplug(t *testing.T) {
	m, f, ctx := sharingFixture(t)
	m.poll(ctx)
	f.traffic(5000, 5000, nil)
	m.poll(ctx)
	// The phone can return between two polls, with only its transport changed.
	f.set(adb.Device{Serial: "synthetic-phone", State: "device", Transport: "2"})
	m.poll(ctx)
	m.poll(ctx)
	if got := trafficOf(m); got == nil || got.DownloadBytes != 0 || f.finds != 2 {
		t.Fatalf("traffic after replug = %+v, lookups = %d", got, f.finds)
	}
	f.set()
	m.poll(ctx)
	if len(m.phoneTraffic) != 0 {
		t.Fatal("kept counters for an unplugged phone")
	}
}

func TestPhoneTrafficStopsWithSharing(t *testing.T) {
	m, _, ctx := sharingFixture(t)
	m.poll(ctx)
	m.poll(ctx)
	if err := m.UsePCInternet("synthetic-phone"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return !m.Snapshot().PhoneSwitching })
	if got := trafficOf(m); got != nil {
		t.Fatalf("traffic remained after sharing ended: %+v", got)
	}
	m.poll(ctx)
	if len(m.phoneTraffic) != 0 {
		t.Fatal("kept counters after sharing ended")
	}
}
