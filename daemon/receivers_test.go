package daemon

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/karamble/logimarchy/fakedev"
	"github.com/karamble/logimarchy/hidpp"
	"github.com/karamble/logimarchy/hidraw"
)

// receiverBench is a machine with one receiver that can be unplugged: a
// LIGHTSPEED one unless product says otherwise.
type receiverBench struct {
	mu      sync.Mutex
	recv    *fakedev.Receiver
	present bool
	product uint16
}

const receiverPath = "/dev/hidraw9"

func (rb *receiverBench) scan() ([]hidraw.Node, error) {
	rb.mu.Lock()
	defer rb.mu.Unlock()
	if !rb.present {
		return nil, nil
	}
	product := rb.product
	if product == 0 {
		product = 0xc539
	}
	return []hidraw.Node{{
		Name: "hidraw9", Path: receiverPath, USBID: fmt.Sprintf("046d:%04x", product), Vendor: 0x046d, Product: product,
		Reports: rb.recv.Reports(), Receiver: hidraw.IsReceiver(product),
	}}, nil
}

func (rb *receiverBench) openBus(n hidraw.Node) (*hidpp.Bus, error) {
	return hidpp.NewBus(rb.recv.Pipe(), rb.recv.Reports()), nil
}

func attachForTest(bus *hidpp.Bus, slot byte) *hidpp.Device {
	return bus.Device(hidpp.Options{Index: slot, SoftwareID: hidpp.SoftwareIDDaemon, Timeout: 500 * time.Millisecond,
		Allow: Allow})
}

// wireless returns the status entry of the device in slot, if it is online.
func wireless(d *Daemon, slot byte) (Device, bool) {
	for _, dev := range d.Status().Devices {
		if dev.Node.Slot == slot {
			return dev, true
		}
	}
	return Device{}, false
}

func TestReceiverSlots(t *testing.T) {
	first, second := fakedev.G502HeroAsFound(), fakedev.G502Hero()
	rb := &receiverBench{recv: fakedev.NewReceiver(), present: true}
	rb.recv.Pair(1, first, 0x407f, 2, true)
	rb.recv.Pair(2, second, 0x4099, 2, false)
	d := New(Options{Version: "test", Scan: rb.scan, OpenBus: rb.openBus, Attach: attachForTest, PollEvery: time.Hour})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { d.Run(ctx, nil, nil); close(done) }()
	t.Cleanup(func() { cancel(); <-done; rb.recv.Close() })

	// The mouse in slot 1 is probed through the receiver, under its own id.
	waitFor(t, "the mouse in slot 1", func() bool {
		dev, ok := wireless(d, 1)
		return ok && dev.Onboard != nil
	})
	dev, _ := wireless(d, 1)
	if dev.Node.USBID != "046d:407f" || dev.Node.Path != receiverPath || dev.Access != "ok" {
		t.Errorf("slot 1 is %+v", dev.Node)
	}
	if _, ok := wireless(d, 2); ok {
		t.Error("the mouse in slot 2 is off but has an entry")
	}
	if writes := rb.recv.RegisterWrites(); len(writes) < 2 || writes[0][0] != 0x00 || writes[1][0] != 0x02 {
		t.Errorf("register writes %x, want the notification flag, then the slot request", writes)
	}
	st := d.Status()
	if len(st.Receivers) != 1 || len(st.Receivers[0].Slots) != 2 || st.Receivers[0].Slots[1].Online {
		t.Errorf("receivers %+v", st.Receivers)
	}

	// A switch reaches the mouse through the receiver.
	target := byte(1)
	if p, _ := first.State(); p == 1 {
		target = 2
	}
	if _, err := d.Dispatch(context.Background(), "mouse.profile.select", []byte(`{"device":"`+dev.Key+`","profile":`+string(rune('0'+target))+`}`)); err != nil {
		t.Fatal(err)
	}
	if p, _ := first.State(); p != target {
		t.Errorf("the mouse in slot 1 is on profile %d, want %d", p, target)
	}

	// The second mouse turns on, the first goes away.
	rb.recv.SetOnline(2, true)
	waitFor(t, "the mouse in slot 2", func() bool {
		dev, ok := wireless(d, 2)
		return ok && dev.Onboard != nil && dev.Node.USBID == "046d:4099"
	})
	rb.recv.SetOnline(1, false)
	waitFor(t, "slot 1 to go", func() bool { _, ok := wireless(d, 1); return !ok })

	// Unplugging the receiver takes everything behind it.
	rb.mu.Lock()
	rb.present = false
	rb.mu.Unlock()
	d.Rescan()
	waitFor(t, "the receiver to go", func() bool {
		st := d.Status()
		return len(st.Devices) == 0 && len(st.Receivers) == 0
	})
}

// A Bolt receiver lists its slots the way a LIGHTSPEED one does, with Bolt's
// protocol byte in each report, and so does a Unifying one.
func TestBoltAndUnifyingReceivers(t *testing.T) {
	for _, tc := range []struct {
		product  uint16
		protocol byte
		name     string
	}{{0xc548, 0x10, "Bolt receiver"}, {0xc52b, 0x04, "Unifying receiver"}} {
		kbd := fakedev.GProKeyboard()
		rb := &receiverBench{recv: fakedev.NewReceiver(), present: true, product: tc.product}
		rb.recv.Protocol = tc.protocol
		rb.recv.Pair(3, kbd, 0xb369, 1, true)
		d := New(Options{Version: "test", Scan: rb.scan, OpenBus: rb.openBus, Attach: attachForTest, PollEvery: time.Hour})
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() { d.Run(ctx, nil, nil); close(done) }()

		waitFor(t, "the keyboard behind the "+tc.name, func() bool {
			dev, ok := wireless(d, 3)
			return ok && dev.PerKey != nil
		})
		if dev, _ := wireless(d, 3); dev.Node.USBID != "046d:b369" {
			t.Errorf("%s: slot 3 is %+v", tc.name, dev.Node)
		}
		if st := d.Status(); len(st.Receivers) != 1 || st.Receivers[0].Name != tc.name {
			t.Errorf("receivers %+v", st.Receivers)
		}
		cancel()
		<-done
		rb.recv.Close()
	}
}
