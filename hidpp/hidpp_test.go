package hidpp_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/karamble/logimarchy/fakedev"
	"github.com/karamble/logimarchy/hidpp"
	"github.com/karamble/logimarchy/hidraw"
)

func open(t *testing.T, f *fakedev.Device, allow hidpp.Allowlist) *hidpp.Device {
	t.Helper()
	d := hidpp.New(f.Pipe(), f.Reports, hidpp.Options{SoftwareID: hidpp.SoftwareIDCLI, Allow: allow, Timeout: 500 * time.Millisecond})
	t.Cleanup(func() { d.Close(); f.Close() })
	return d
}

func TestProbeReadsOfAHero(t *testing.T) {
	f := fakedev.G502Hero()
	d := open(t, f, hidpp.ReadOnly)
	ctx := context.Background()

	major, minor, err := d.Protocol(ctx)
	if err != nil || major != 4 || minor != 2 {
		t.Fatalf("protocol %d.%d, %v", major, minor, err)
	}
	name, err := d.Name(ctx)
	if err != nil || name != "G502 HERO Gaming Mouse" {
		t.Fatalf("name %q, %v", name, err)
	}
	kind, err := d.Kind(ctx)
	if err != nil || kind != "mouse" {
		t.Fatalf("kind %q, %v", kind, err)
	}
	info, err := d.Info(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(info.Firmware) != 2 || info.Firmware[0].Version != "U1 27.03.B0010" || !info.Firmware[0].Active {
		t.Errorf("firmware %+v", info.Firmware)
	}
	features, err := d.Features(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(features) != 19 || features[12].ID != hidpp.FeatureOnboardProfiles || features[12].Name != "onboard profiles" {
		t.Fatalf("features %+v", features)
	}
	if has, err := d.Has(ctx, hidpp.FeaturePerKeyLighting); has || err != nil {
		t.Errorf("a mouse has per-key lighting: %v %v", has, err)
	}
}

// The G Pro keyboard's interface declares no short report, so even a
// three-byte request must go out as a long one.
func TestKeyboardWithoutShortReportGetsLongFrames(t *testing.T) {
	f := fakedev.G502Hero()
	f.Reports = hidraw.Reports{Long: true, VeryLong: true}
	d := open(t, f, hidpp.ReadOnly)
	if _, _, err := d.Protocol(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, c := range f.Requests() {
		if c.Size != 20 {
			t.Fatalf("a request went out as %d bytes, want 20", c.Size)
		}
	}
	m := fakedev.G502Hero()
	md := open(t, m, hidpp.ReadOnly)
	if _, _, err := md.Protocol(context.Background()); err != nil {
		t.Fatal(err)
	}
	if size := m.Requests()[0].Size; size != 7 {
		t.Errorf("the mouse got a %d byte ping, want the 7 byte short report", size)
	}
}

// hidraw hands every reader every report, so a reply to another program's
// request for the same feature and function arrives first. It must be
// skipped, not taken as ours.
func TestRepliesForAnotherSoftwareIDAreIgnored(t *testing.T) {
	f := fakedev.G502Hero()
	f.Noise = true
	d := open(t, f, hidpp.ReadOnly)
	name, err := d.Name(context.Background())
	if err != nil || name != "G502 HERO Gaming Mouse" {
		t.Fatalf("name %q, %v", name, err)
	}
}

func TestBusyIsRetried(t *testing.T) {
	f := fakedev.G502Hero()
	f.BusyEvery = 2
	d := open(t, f, hidpp.ReadOnly)
	if _, err := d.Name(context.Background()); err != nil {
		t.Fatalf("a busy answer was not retried: %v", err)
	}
}

func TestErrorsNameTheFeature(t *testing.T) {
	f := fakedev.G502Hero()
	d := open(t, f, hidpp.ReadOnly)
	// Function 1 of the firmware feature with an entity the fake does not have.
	_, err := d.Call(context.Background(), hidpp.FeatureFirmware, 1, 9)
	e, ok := errors.AsType[*hidpp.Error](err)
	if !ok || e.Code != hidpp.ErrCodeInvalidArgument || e.Feature != hidpp.FeatureFirmware {
		t.Fatalf("got %v", err)
	}
}

// Nothing off the allowlist reaches the device, not even its feature lookup.
func TestAllowlistRefusesBeforeSending(t *testing.T) {
	f := fakedev.G502Hero()
	d := open(t, f, hidpp.ReadOnly)
	before := f.Calls()
	_, err := d.Call(context.Background(), hidpp.FeatureOnboardProfiles, 6, 0, 1, 0, 0, 0, 0xFF)
	if _, ok := errors.AsType[*hidpp.NotAllowedError](err); !ok {
		t.Fatalf("a memory write passed the read-only list: %v", err)
	}
	if f.Calls() != before {
		t.Error("the refused call reached the device")
	}
}

func TestMissingFeatureIsCached(t *testing.T) {
	f := fakedev.G502Hero()
	allow := hidpp.ReadOnly.With(hidpp.Allowlist{hidpp.FeaturePerKeyLighting: {0}})
	d := open(t, f, allow)
	ctx := context.Background()
	for range 3 {
		if _, err := d.Call(ctx, hidpp.FeaturePerKeyLighting, 0); !errors.Is(err, hidpp.ErrNotSupported) {
			t.Fatalf("got %v", err)
		}
	}
	if n := f.Calls(); n != 1 {
		t.Errorf("the device was asked %d times, want one lookup", n)
	}
}

func TestSilentDeviceTimesOut(t *testing.T) {
	f := fakedev.G502Hero()
	f.Silent = true
	d := open(t, f, hidpp.ReadOnly)
	start := time.Now()
	_, _, err := d.Protocol(context.Background())
	if !errors.Is(err, hidpp.ErrTimeout) {
		t.Fatalf("got %v", err)
	}
	if time.Since(start) > 2*time.Second {
		t.Error("the timeout did not apply")
	}
	// A context deadline shorter than the device timeout wins.
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, _, err := d.Protocol(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("got %v", err)
	}
}

// A device unplugged mid-call fails the call at once rather than after the
// timeout, and every later call fails the same way.
func TestDeviceGoneFailsWaitingCall(t *testing.T) {
	f := fakedev.G502Hero()
	f.Silent = true
	conn := f.Pipe()
	d := hidpp.New(conn, f.Reports, hidpp.Options{Allow: hidpp.ReadOnly, Timeout: 5 * time.Second})
	defer d.Close()
	done := make(chan error, 1)
	go func() { _, _, err := d.Protocol(context.Background()); done <- err }()
	time.Sleep(50 * time.Millisecond)
	f.Close()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("a call to a vanished device succeeded")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the call kept waiting for a device that is gone")
	}
	<-d.Done()
	if _, err := d.Name(context.Background()); err == nil {
		t.Error("a later call succeeded")
	}
}

func TestNotificationsAreDelivered(t *testing.T) {
	f := fakedev.G502Hero()
	d := open(t, f, hidpp.ReadOnly)
	// DPI index changed, from the onboard profiles feature at index 12.
	report := make([]byte, 20)
	copy(report, []byte{0x11, 0xFF, 12, 0x10, 2})
	if err := f.Send(report); err != nil {
		t.Fatal(err)
	}
	select {
	case n := <-d.Notifications():
		if n.FeatureIndex != 12 || n.Function != 1 || n.Params[0] != 2 {
			t.Errorf("got %+v", n)
		}
	case <-time.After(time.Second):
		t.Fatal("no notification")
	}
}
