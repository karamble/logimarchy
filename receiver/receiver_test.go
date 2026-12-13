package receiver_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/karamble/logimarchy/fakedev"
	"github.com/karamble/logimarchy/hidpp"
	"github.com/karamble/logimarchy/receiver"
)

type rig struct {
	recv  *fakedev.Receiver
	bus   *hidpp.Bus
	ctl   *hidpp.Device
	mouse *fakedev.Device
	other *fakedev.Device
}

func newRig(t *testing.T) *rig {
	t.Helper()
	r := &rig{recv: fakedev.NewReceiver(), mouse: fakedev.G502Hero(), other: fakedev.G502Hero()}
	r.recv.Pair(1, r.mouse, 0x407f, 2, true)
	r.recv.Pair(2, r.other, 0x4099, 2, false)
	r.bus = hidpp.NewBus(r.recv.Pipe(), r.recv.Reports())
	t.Cleanup(func() { r.bus.Close(); r.recv.Close() })
	r.ctl = r.bus.Device(hidpp.Options{Index: hidpp.DeviceDirect, SoftwareID: hidpp.SoftwareIDDaemon, Registers: receiver.Registers})
	return r
}

func (r *rig) link(t *testing.T) hidpp.Link {
	t.Helper()
	select {
	case l := <-r.bus.Links():
		return l
	case <-time.After(2 * time.Second):
		t.Fatal("no link report")
		return hidpp.Link{}
	}
}

// Switching notifications on writes the one flag, and only once; asking
// then reports every paired slot, online or not.
func TestListThePairedSlots(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	r.recv.Flags = [3]byte{0x00, 0x08, 0x00} // another program's software-present flag
	if err := receiver.EnableNotifications(ctx, r.ctl); err != nil {
		t.Fatal(err)
	}
	if err := receiver.EnableNotifications(ctx, r.ctl); err != nil {
		t.Fatal(err)
	}
	writes := r.recv.RegisterWrites()
	if len(writes) != 1 || writes[0] != [4]byte{0x00, 0x00, 0x09, 0x00} {
		t.Errorf("register writes %x, want one write keeping the other flag", writes)
	}
	if err := receiver.Ask(ctx, r.ctl); err != nil {
		t.Fatal(err)
	}
	got := map[byte]hidpp.Link{}
	for range 2 {
		l := r.link(t)
		got[l.Slot] = l
	}
	if l := got[1]; l.WPID != 0x407f || !l.Online() || l.Kind() != 2 {
		t.Errorf("slot 1: %+v", l)
	}
	if l := got[2]; l.WPID != 0x4099 || l.Online() {
		t.Errorf("slot 2: %+v", l)
	}
	r.recv.SetOnline(2, true)
	if l := r.link(t); l.Slot != 2 || !l.Online() {
		t.Errorf("connecting slot 2 reported %+v", l)
	}
}

// The devices in two slots answer on the same node, each at its own index,
// even asked at once.
func TestSlotsShareTheNode(t *testing.T) {
	r := newRig(t)
	r.recv.SetOnline(2, true)
	ctx := context.Background()
	a := r.bus.Device(hidpp.Options{Index: 1, SoftwareID: hidpp.SoftwareIDDaemon, Allow: hidpp.ReadOnly})
	b := r.bus.Device(hidpp.Options{Index: 2, SoftwareID: hidpp.SoftwareIDDaemon, Allow: hidpp.ReadOnly})
	r.mouse.Name, r.other.Name = "first", "second"
	var wg sync.WaitGroup
	names := make([]string, 2)
	for i, d := range []*hidpp.Device{a, b} {
		wg.Go(func() {
			for range 5 {
				name, err := d.Name(ctx)
				if err != nil {
					t.Error(err)
					return
				}
				names[i] = name
			}
		})
	}
	wg.Wait()
	if names[0] != "first" || names[1] != "second" {
		t.Errorf("names %q, each slot should answer for itself", names)
	}
	// Leaving the bus stops one device, not the node.
	a.Close()
	select {
	case <-a.Done():
	case <-time.After(time.Second):
		t.Fatal("a closed device is not done")
	}
	if _, err := b.Name(ctx); err != nil {
		t.Errorf("the other slot stopped with it: %v", err)
	}
}

func TestOnlyListedRegistersAreWritten(t *testing.T) {
	r := newRig(t)
	err := r.ctl.WriteRegister(context.Background(), 0xB5, [3]byte{})
	if _, ok := errors.AsType[*hidpp.RegisterError](err); !ok {
		t.Errorf("writing register 0xB5 = %v, want a RegisterError", err)
	}
	if n := len(r.recv.RegisterWrites()); n != 0 {
		t.Errorf("%d writes reached the receiver", n)
	}
	// The receiver answers a HID++ 2.0 ping with a HID++ 1.0 error, which
	// says it speaks HID++ 1.0.
	if major, _, err := r.ctl.Protocol(context.Background()); err != nil || major != 1 {
		t.Errorf("the receiver's protocol is %d, %v; want 1.0", major, err)
	}
}

// Closing the node stops every device on it.
func TestClosingTheBusStopsEveryDevice(t *testing.T) {
	r := newRig(t)
	a := r.bus.Device(hidpp.Options{Index: 1, SoftwareID: hidpp.SoftwareIDDaemon, Allow: hidpp.ReadOnly})
	r.bus.Close()
	for _, d := range []*hidpp.Device{a, r.ctl} {
		select {
		case <-d.Done():
		case <-time.After(time.Second):
			t.Fatal("a device outlived its bus")
		}
		if !errors.Is(d.Err(), hidpp.ErrClosed) {
			t.Errorf("err %v", d.Err())
		}
	}
}

// List reads, and asks, but never switches the reports on itself.
func TestListLeavesTheSettingsAlone(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	if _, err := receiver.List(ctx, r.ctl, r.bus.Links(), 100*time.Millisecond); !errors.Is(err, receiver.ErrReportsOff) {
		t.Errorf("with the reports off: %v", err)
	}
	if n := len(r.recv.RegisterWrites()); n != 0 {
		t.Errorf("%d register writes with the reports off", n)
	}
	r.recv.Flags = [3]byte{0x00, 0x01, 0x00}
	links, err := receiver.List(ctx, r.ctl, r.bus.Links(), 100*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	if len(links) != 2 || links[0].Slot != 1 || links[1].Slot != 2 {
		t.Errorf("links %+v", links)
	}
	for _, w := range r.recv.RegisterWrites() {
		if w[0] != receiver.RegConnections {
			t.Errorf("List wrote register %#x", w[0])
		}
	}
}
