package daemon

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/karamble/logimarchy/fakedev"
	"github.com/karamble/logimarchy/hidpp"
	"github.com/karamble/logimarchy/hidraw"
	"github.com/karamble/logimarchy/proto"
	"github.com/karamble/logimarchy/udev"
)

// bench is a machine with fake devices that can be plugged and unplugged.
type bench struct {
	mu      sync.Mutex
	present map[string]*fakedev.Device
	denied  map[string]bool
	// grant, when set, is the daemon's Grant.
	grant func(hidraw.Node) (*udev.Grant, string)
	// legacy is the old rule the daemon finds, or nil, and lingering the
	// nodes that keep its access once it is gone.
	legacy    *udev.Legacy
	lingering []string
	outdated  []udev.Outdated
}

func (b *bench) findOutdated() []udev.Outdated {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.outdated
}

// canOpen answers as the access check does: a denied node is an access
// error.
func (b *bench) canOpen(n hidraw.Node) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.denied[n.Path] {
		return &hidraw.AccessError{Path: n.Path, Err: syscall.EACCES}
	}
	return nil
}

func (b *bench) legacyState() (*udev.Legacy, []string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.legacy, b.lingering
}

func newBench() *bench {
	return &bench{present: map[string]*fakedev.Device{}, denied: map[string]bool{}}
}

func (b *bench) plug(path string, f *fakedev.Device) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.present[path] = f
}

func (b *bench) unplug(path string) *fakedev.Device {
	b.mu.Lock()
	defer b.mu.Unlock()
	f := b.present[path]
	delete(b.present, path)
	return f
}

func (b *bench) scan() ([]hidraw.Node, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	var nodes []hidraw.Node
	for path, f := range b.present {
		id, pid := "046d:c08b", uint16(0xc08b)
		if f.Name == "PRO Gaming Keyboard" {
			id, pid = "046d:c339", 0xc339
		}
		nodes = append(nodes, hidraw.Node{Name: path, Path: path, USBID: id, Vendor: 0x046d, Product: pid, Reports: f.Reports})
	}
	return nodes, nil
}

func (b *bench) open(n hidraw.Node) (*hidpp.Device, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.denied[n.Path] {
		return nil, &hidraw.AccessError{Path: n.Path, Err: syscall.EACCES}
	}
	f := b.present[n.Path]
	return hidpp.New(f.Pipe(), f.Reports, hidpp.Options{SoftwareID: hidpp.SoftwareIDDaemon, Allow: Allow, Timeout: 500 * time.Millisecond}), nil
}

func start(t *testing.T, b *bench) (*Daemon, context.CancelFunc, chan struct{}) {
	t.Helper()
	d := New(Options{Version: "test", Scan: b.scan, Open: b.open, Grant: b.grant, LegacyState: b.legacyState, Outdated: b.findOutdated, CanOpen: b.canOpen, PollEvery: time.Hour})
	ctx, cancel := context.WithCancel(context.Background())
	hot := make(chan struct{}, 1)
	done := make(chan struct{})
	go func() { d.Run(ctx, hot, nil); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	return d, cancel, hot
}

// waitFor polls cond until it holds or the test gives up.
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("gave up waiting for %s", what)
}

func probed(d *Daemon, n int) func() bool {
	return func() bool {
		s := d.Status()
		if len(s.Devices) != n {
			return false
		}
		for _, dev := range s.Devices {
			if dev.Access == "ok" && dev.Protocol == "" {
				return false
			}
		}
		return true
	}
}

func TestDevicesArriveAndLeave(t *testing.T) {
	b := newBench()
	b.plug("/dev/hidraw6", fakedev.G502HeroAsFound())
	d, _, hot := start(t, b)
	waitFor(t, "the mouse to be probed", probed(d, 1))

	s := d.Status()
	m := s.Devices[0]
	if !s.Ready || m.Access != "ok" || m.Name != "G502 HERO Gaming Mouse" || m.Onboard == nil || m.Onboard.Profile != 4 {
		t.Fatalf("status %+v", s)
	}

	second := fakedev.G502Hero()
	b.plug("/dev/hidraw9", second)
	hot <- struct{}{}
	waitFor(t, "the second device", probed(d, 2))

	b.unplug("/dev/hidraw9")
	hot <- struct{}{}
	waitFor(t, "the second device to go", probed(d, 1))
}

// A device unplugged while open stops answering; its actor asks for a rescan
// and the device leaves the status without waiting for the poll.
func TestUnpluggedDeviceIsNoticedWithoutPolling(t *testing.T) {
	b := newBench()
	b.plug("/dev/hidraw6", fakedev.G502HeroAsFound())
	d, _, _ := start(t, b)
	waitFor(t, "the mouse", probed(d, 1))
	f := b.unplug("/dev/hidraw6")
	f.Close()
	waitFor(t, "the mouse to go", probed(d, 0))
}

func TestANodeTheUserMayNotOpenIsReported(t *testing.T) {
	b := newBench()
	b.plug("/dev/hidraw6", fakedev.G502HeroAsFound())
	b.denied["/dev/hidraw6"] = true
	b.grant = func(n hidraw.Node) (*udev.Grant, string) {
		return &udev.Grant{File: "/etc/udev/rules.d/70-logimarchy-046d-c08b.rules", Command: "add " + n.Path}, ""
	}
	d, _, hot := start(t, b)
	waitFor(t, "the denied node", func() bool { return len(d.Status().Devices) == 1 })
	s := d.Status()
	if s.Ready || s.Devices[0].Access != "denied" {
		t.Fatalf("status %+v", s)
	}
	// It comes with what adding it takes.
	if add := s.Devices[0].Add; add == nil || add.Command != "add /dev/hidraw6" {
		t.Errorf("add = %+v", add)
	}
	// The rule arrives; the next rescan opens it.
	b.mu.Lock()
	delete(b.denied, "/dev/hidraw6")
	b.mu.Unlock()
	hot <- struct{}{}
	waitFor(t, "access", func() bool { s := d.Status(); return s.Ready && probed(d, 1)() })
}

// Access taken back from a device the daemon holds open, as clearing what
// an old rule opened does, lets go of it, so it shows as not added instead
// of working on a handle opened before.
func TestAccessTakenBackLetsGoOfTheDevice(t *testing.T) {
	b := newBench()
	b.plug("/dev/hidraw6", fakedev.G502HeroAsFound())
	d, _, hot := start(t, b)
	waitFor(t, "the mouse", probed(d, 1))
	b.mu.Lock()
	b.denied["/dev/hidraw6"] = true
	b.mu.Unlock()
	hot <- struct{}{}
	waitFor(t, "the mouse to be let go of", func() bool {
		s := d.Status()
		return len(s.Devices) == 1 && s.Devices[0].Access == "denied"
	})
}

// The old rule shows in the status while it is installed, and its going is
// a change the status is sent again for.
func TestLegacyRuleIsReported(t *testing.T) {
	b := newBench()
	b.legacy = &udev.Legacy{File: "/etc/udev/rules.d/70-logimarchy.rules", Command: "take it out"}
	d, _, hot := start(t, b)
	waitFor(t, "the old rule", func() bool { return d.Status().LegacyRule != nil })
	if got := d.Status().LegacyRule.Command; got != "take it out" {
		t.Errorf("command = %q", got)
	}
	// Gone, with its access still on a node until the device is plugged
	// in again: that is a change too, and shows.
	b.mu.Lock()
	b.legacy, b.lingering = nil, []string{"hidraw3"}
	b.mu.Unlock()
	hot <- struct{}{}
	waitFor(t, "the old rule to go", func() bool {
		s := d.Status()
		return s.LegacyRule == nil && len(s.Lingering) == 1 && s.Lingering[0] == "hidraw3"
	})
	b.mu.Lock()
	b.lingering = nil
	b.mu.Unlock()
	hot <- struct{}{}
	waitFor(t, "the access to end", func() bool { return d.Status().Lingering == nil })

	// A device rule in an earlier form shows, and goes once rewritten.
	b.mu.Lock()
	b.outdated = []udev.Outdated{{File: "/etc/udev/rules.d/70-logimarchy-046d-c545.rules", Command: "rewrite it"}}
	b.mu.Unlock()
	hot <- struct{}{}
	waitFor(t, "the outdated rule", func() bool {
		s := d.Status()
		return len(s.OutdatedRules) == 1 && s.OutdatedRules[0].Command == "rewrite it"
	})
	b.mu.Lock()
	b.outdated = nil
	b.mu.Unlock()
	hot <- struct{}{}
	waitFor(t, "the rewrite", func() bool { return d.Status().OutdatedRules == nil })
}

// A session gets the status first and again on every change, and its
// requests are answered by the same ops the panel and the command line use.
func TestSessionsSeeEveryChange(t *testing.T) {
	b := newBench()
	d, _, hot := start(t, b)

	pr, pw := io.Pipe()
	sess := proto.NewSession(pw)

	lines := make(chan map[string]any, 64)
	go func() {
		sc := bufio.NewScanner(pr)
		sc.Buffer(make([]byte, 1<<20), 1<<20)
		for sc.Scan() {
			var m map[string]any
			if json.Unmarshal(sc.Bytes(), &m) == nil {
				lines <- m
			}
		}
	}()
	detach := d.Attach(sess)
	defer detach()
	next := func() map[string]any {
		select {
		case m := <-lines:
			return m
		case <-time.After(5 * time.Second):
			t.Fatal("no event")
			return nil
		}
	}
	if m := next(); m["ev"] != "status" || len(m["data"].(map[string]any)["devices"].([]any)) != 0 {
		t.Fatalf("first line %v", m)
	}
	b.plug("/dev/hidraw6", fakedev.G502HeroAsFound())
	hot <- struct{}{}
	for {
		m := next()
		devs := m["data"].(map[string]any)["devices"].([]any)
		if len(devs) == 1 && devs[0].(map[string]any)["protocol"] == "4.2" {
			break
		}
	}
	pw.Close()
}

// A client that never reads must not stall the daemon or anyone else.
func TestAStalledSessionDelaysNobody(t *testing.T) {
	b := newBench()
	d, _, hot := start(t, b)
	_, stalled := io.Pipe() // nothing ever reads the other end
	detach := d.Attach(proto.NewSession(stalled))
	defer detach()
	for range outboxSize * 2 {
		d.broadcastStatus()
	}
	b.plug("/dev/hidraw6", fakedev.G502HeroAsFound())
	hot <- struct{}{}
	waitFor(t, "the mouse despite the stalled session", probed(d, 1))
}

func TestDispatch(t *testing.T) {
	d := New(Options{Version: "test", Scan: newBench().scan})
	if r, err := d.Dispatch(context.Background(), "status", nil); err != nil || r.(Status).Version != "test" {
		t.Errorf("status: %v %v", r, err)
	}
	if _, err := d.Dispatch(context.Background(), "frobnicate", nil); err == nil {
		t.Error("an unknown op was answered")
	}
}

func TestIsHidrawEvent(t *testing.T) {
	kernel := []byte("add@/devices/pci0000:00/usb3/3-4/hidraw/hidraw6\x00ACTION=add\x00DEVPATH=/devices/x\x00SUBSYSTEM=hidraw\x00DEVNAME=hidraw6\x00")
	if !isHidrawEvent(kernel) {
		t.Error("missed a hidraw add")
	}
	if isHidrawEvent([]byte("change@/x\x00ACTION=change\x00SUBSYSTEM=hidraw\x00")) {
		t.Error("a change event triggered a rescan")
	}
	if isHidrawEvent([]byte("add@/x\x00ACTION=add\x00SUBSYSTEM=net\x00INTERFACE=enp0s13f0u3u1u4\x00")) {
		t.Error("a network event triggered a rescan")
	}
	if isHidrawEvent([]byte("add@/x\x00ACTION=add\x00SUBSYSTEM=hidrawish\x00")) {
		t.Error("matched a subsystem that only starts with hidraw")
	}
}

func mouseState(d *Daemon) Device {
	for _, dev := range d.Status().Devices {
		if dev.Onboard != nil {
			return dev
		}
	}
	return Device{}
}

// Switching profiles from the panel, then the mouse's own DPI button: both
// end with the new DPI in the status and in a live event every session gets.
func TestProfileSwitchAndTheMousesOwnDPIButton(t *testing.T) {
	b := newBench()
	f := fakedev.G502HeroAsFound()
	b.plug("/dev/hidraw6", f)
	d, _, _ := start(t, b)
	waitFor(t, "the mouse", probed(d, 1))

	m := mouseState(d)
	if m.Key != "046d:c08b/01020304" || m.Onboard.Profile != 4 || m.DPI.Current != 3200 || len(m.Onboard.Profiles) != 5 {
		t.Fatalf("as found: key %q profile %d dpi %d profiles %d", m.Key, m.Onboard.Profile, m.DPI.Current, len(m.Onboard.Profiles))
	}

	pr, pw := io.Pipe()
	events := make(chan map[string]any, 64)
	go func() {
		sc := bufio.NewScanner(pr)
		sc.Buffer(make([]byte, 1<<20), 1<<20)
		for sc.Scan() {
			var ev map[string]any
			if json.Unmarshal(sc.Bytes(), &ev) == nil && ev["ev"] == "live" {
				events <- ev["data"].(map[string]any)
			}
		}
	}()
	detach := d.Attach(proto.NewSession(pw))
	defer detach()

	args, _ := json.Marshal(map[string]any{"device": m.Key, "profile": 1})
	if _, err := d.Dispatch(context.Background(), "mouse.profile.select", args); err != nil {
		t.Fatal(err)
	}
	if m := mouseState(d); m.Onboard.Profile != 1 || m.DPI.Current != 1250 {
		t.Fatalf("after selecting profile 1: profile %d dpi %d", m.Onboard.Profile, m.DPI.Current)
	}

	if err := f.PressDPIButton(+1); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the DPI button to show", func() bool { return mouseState(d).DPI.Current == 2000 })
	deadline := time.After(5 * time.Second)
	for {
		select {
		case ev := <-events:
			if ev["dpi"] == float64(2000) && ev["dpiIndex"] == float64(1) {
				return
			}
		case <-deadline:
			t.Fatal("no live event carried the new DPI")
		}
	}
}

func TestRequestsForADeviceThatIsNotThere(t *testing.T) {
	b := newBench()
	d, _, _ := start(t, b)
	args, _ := json.Marshal(map[string]any{"device": "046d:c08b/ffffffff", "profile": 1})
	_, err := d.Dispatch(context.Background(), "mouse.profile.select", args)
	if e, ok := err.(*proto.Error); !ok || e.Kind != "no_device" {
		t.Fatalf("got %v", err)
	}
	if _, err := d.Dispatch(context.Background(), "mouse.dpi.select", []byte("{not json")); err == nil {
		t.Error("arguments that do not parse were accepted")
	}
}

// A DPI step the active profile does not use is refused in the terms the
// caller used, steps counted from 1.
func TestDPIStepOutOfRange(t *testing.T) {
	b := newBench()
	b.plug("/dev/hidraw6", fakedev.G502HeroAsFound())
	d, _ := startWithStore(t, b)
	waitFor(t, "the mouse", probed(d, 1))
	raw, _ := json.Marshal(map[string]any{"device": mouseState(d).Key, "index": 8})
	_, err := d.Dispatch(context.Background(), "mouse.dpi.select", raw)
	if err == nil || !strings.Contains(err.Error(), "no DPI step 9") {
		t.Errorf("got %v, want a refusal naming step 9", err)
	}
}
