package daemon

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/karamble/logimarchy/fakedev"
	"github.com/karamble/logimarchy/onboard"
	"github.com/karamble/logimarchy/proto"
	"github.com/karamble/logimarchy/store"
)

func startWithStore(t *testing.T, b *bench) (*Daemon, *store.Dir) {
	t.Helper()
	dir, err := store.Open(filepath.Join(t.TempDir(), "logimarchy"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { dir.Close() })
	d := New(Options{Version: "test", Scan: b.scan, Open: b.open, PollEvery: time.Hour, Store: dir})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { d.Run(ctx, nil, nil); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	return d, dir
}

func editOp(d *Daemon, key string, a map[string]any) (any, error) {
	a["device"] = key
	args, _ := json.Marshal(a)
	return d.Dispatch(context.Background(), "mouse.profile.edit", args)
}

// The user's setup: three steps and a quick-button step in profile 1, the
// other profiles switched off, profile 1 active.
func TestEditWritesTheSetupAndSwitchesTheRestOff(t *testing.T) {
	b := newBench()
	f := fakedev.G502HeroAsFound()
	b.plug("/dev/hidraw6", f)
	d, dir := startWithStore(t, b)
	waitFor(t, "the mouse", probed(d, 1))
	key := mouseState(d).Key

	setup := map[string]any{"profile": 1, "dpi": []int{800, 1600, 3200, 400}, "defaultIndex": 1, "shiftIndex": 3, "only": true, "activate": true}
	res, err := editOp(d, key, setup)
	if err != nil {
		t.Fatal(err)
	}
	r := res.(EditResult)
	if r.Backup == "" || len(r.Written) != 2 || r.Reload != "" {
		t.Errorf("result %+v", r)
	}
	if _, err := os.Stat(r.Backup); err != nil {
		t.Errorf("the backup is not on disk: %v", err)
	}
	if !filepath.IsAbs(r.Backup) || filepath.Dir(filepath.Dir(r.Backup)) != filepath.Join(dir.Path(), "backups") {
		t.Errorf("backup at %s", r.Backup)
	}

	p1, _ := onboard.ParseProfile(f.Sectors[0x0001], 11)
	if p1.DPI[0] != 800 || p1.DPI[3] != 400 || p1.DPI[4] != 0 || p1.ShiftDPI != 3 || p1.DefaultDPI != 1 {
		t.Errorf("profile 1 now %v default %d shift %d", p1.DPI, p1.DefaultDPI, p1.ShiftDPI)
	}
	entries, _ := onboard.ParseDirectory(f.Sectors[0x0000])
	for _, e := range entries {
		if e.Enabled != (e.Sector == 1) {
			t.Errorf("profile %d enabled %v", e.Sector, e.Enabled)
		}
	}
	if profile, slot := f.State(); profile != 1 || slot != 1 {
		t.Errorf("active profile %d slot %d, want profile 1 on its default slot 1", profile, slot)
	}
	// Bytes the edit did not name are as they were: name, buttons, LEDs.
	before := fakedev.G502HeroAsFound().Sectors[0x0001]
	for _, off := range onboard.Changed(before, f.Sectors[0x0001]) {
		if off > 12 && off < 254 {
			t.Errorf("byte %d changed", off)
		}
	}
	waitFor(t, "the status to show it", func() bool {
		m := mouseState(d)
		return m.Onboard.Profile == 1 && len(m.Onboard.Profiles) == 5 && m.Onboard.Profiles[0].DPI[0] == 800
	})
}

// Rewriting the active profile makes the firmware load it, so the sensor
// runs at the new DPI without a replug.
func TestEditingTheActiveProfileTakesEffect(t *testing.T) {
	b := newBench()
	f := fakedev.G502HeroAsFound()
	b.plug("/dev/hidraw6", f)
	d, _ := startWithStore(t, b)
	waitFor(t, "the mouse", probed(d, 1))
	key := mouseState(d).Key

	res, err := editOp(d, key, map[string]any{"profile": 4, "dpi": []int{2000, 4000}, "accept": true})
	if err != nil {
		t.Fatal(err)
	}
	if r := res.(EditResult); r.Reload != onboard.ReloadReselect {
		t.Errorf("reload %q", r.Reload)
	}
	waitFor(t, "the new DPI", func() bool { return mouseState(d).DPI.Current == 2000 })
}

// A layout not verified on hardware is refused without the user's
// acceptance, and nothing is written.
func TestUnverifiedLayoutNeedsAcceptance(t *testing.T) {
	b := newBench()
	f := fakedev.G502HeroAsFound()
	b.plug("/dev/hidraw6", f)
	d, _ := startWithStore(t, b)
	waitFor(t, "the mouse", probed(d, 1))
	saved := verifiedLayouts
	verifiedLayouts = map[string]string{}
	t.Cleanup(func() { verifiedLayouts = saved })
	_, err := editOp(d, mouseState(d).Key, map[string]any{"profile": 1, "dpi": []int{800}})
	if pe, ok := err.(*proto.Error); !ok || pe.Kind != "not_accepted" {
		t.Fatalf("got %v", err)
	}
	if f.WriteCount() != 0 {
		t.Fatal("the refused edit wrote")
	}
	if _, err := editOp(d, mouseState(d).Key, map[string]any{"profile": 1, "dpi": []int{800}, "accept": true}); err != nil {
		t.Fatalf("accepted edit: %v", err)
	}
}

// Activating a profile whose memory already holds the edit writes nothing
// and still starts it on its default step.
func TestActivateWithNothingToWriteStillStartsOnTheDefault(t *testing.T) {
	b := newBench()
	f := fakedev.G502HeroAsFound()
	b.plug("/dev/hidraw6", f)
	d, _ := startWithStore(t, b)
	waitFor(t, "the mouse", probed(d, 1))
	key := mouseState(d).Key
	setup := map[string]any{"profile": 1, "dpi": []int{400, 800, 1600, 3200}, "defaultIndex": 3, "shiftIndex": 0, "only": true, "activate": true}
	if _, err := editOp(d, key, setup); err != nil {
		t.Fatal(err)
	}
	f.SetDPIIndex(0)
	writes := f.WriteCount()
	res, err := editOp(d, key, setup)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.(EditResult).Written) != 0 || f.WriteCount() != writes {
		t.Errorf("a repeat wrote %v", res.(EditResult).Written)
	}
	if _, slot := f.State(); slot != 3 {
		t.Errorf("slot %d, want the default slot 3", slot)
	}
}

func TestEditRefusesWhatTheMouseCannotDo(t *testing.T) {
	b := newBench()
	f := fakedev.G502HeroAsFound()
	b.plug("/dev/hidraw6", f)
	d, _ := startWithStore(t, b)
	waitFor(t, "the mouse", probed(d, 1))
	key := mouseState(d).Key
	for _, a := range []map[string]any{
		{"profile": 1, "dpi": []int{30000}, "accept": true},
		{"profile": 9, "dpi": []int{800}, "accept": true},
		{"profile": 1, "dpi": []int{800}, "shiftIndex": 2, "accept": true},
	} {
		if _, err := editOp(d, key, a); err == nil || err.(*proto.Error).Kind != proto.KindInvalid {
			t.Errorf("%v: %v", a, err)
		}
	}
	if n := f.WriteCount(); n != 0 {
		t.Errorf("%d writes reached the mouse", n)
	}
}

func TestSelfTestOp(t *testing.T) {
	b := newBench()
	b.plug("/dev/hidraw6", fakedev.G502HeroAsFound())
	d, _ := startWithStore(t, b)
	waitFor(t, "the mouse", probed(d, 1))
	args, _ := json.Marshal(map[string]any{"device": mouseState(d).Key})
	res, err := d.Dispatch(context.Background(), "mouse.selftest", args)
	if err != nil {
		t.Fatal(err)
	}
	r := res.(map[string]any)["report"].(onboard.SelfTestReport)
	if !r.Passed || !r.Restored {
		t.Errorf("report %+v", r)
	}
}

// Identify starts the button spy, presses arrive as buttons events naming
// the physical button, and stopping turns the spy off.
func TestIdentify(t *testing.T) {
	b := newBench()
	f := fakedev.G502HeroAsFound()
	b.plug("/dev/hidraw6", f)
	d, _ := startWithStore(t, b)
	waitFor(t, "the mouse", probed(d, 1))
	key := mouseState(d).Key

	pr, pw := io.Pipe()
	pressed := make(chan []any, 8)
	go func() {
		sc := bufio.NewScanner(pr)
		for sc.Scan() {
			var ev map[string]any
			if json.Unmarshal(sc.Bytes(), &ev) == nil && ev["ev"] == "buttons" {
				pressed <- ev["data"].(map[string]any)["pressed"].([]any)
			}
		}
	}()
	detach := d.Attach(proto.NewSession(pw))
	defer detach()

	on, _ := json.Marshal(map[string]any{"device": key, "on": true})
	if _, err := d.Dispatch(context.Background(), "mouse.identify", on); err != nil {
		t.Fatal(err)
	}
	if err := f.PressButtons(9); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-pressed:
		if len(got) != 1 || got[0] != float64(9) {
			t.Errorf("pressed %v, want button 9", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no buttons event")
	}
	off, _ := json.Marshal(map[string]any{"device": key, "on": false})
	if _, err := d.Dispatch(context.Background(), "mouse.identify", off); err != nil {
		t.Fatal(err)
	}
}

// Binding the profile button to F13 through the op writes those bytes only.
func TestEditButtonsThroughTheOp(t *testing.T) {
	b := newBench()
	f := fakedev.G502HeroAsFound()
	b.plug("/dev/hidraw6", f)
	d, _ := startWithStore(t, b)
	waitFor(t, "the mouse", probed(d, 1))
	before := append([]byte(nil), f.Sectors[0x0004]...)
	if _, err := editOp(d, mouseState(d).Key, map[string]any{"profile": 4, "buttons": map[string]string{"9": "key:f13"}}); err != nil {
		t.Fatal(err)
	}
	p, _ := onboard.ParseProfile(f.Sectors[0x0004], 11)
	if p.Buttons[8].Text != "F13" {
		t.Errorf("button 9 is %q", p.Buttons[8].Text)
	}
	if got := onboard.Changed(before, f.Sectors[0x0004]); len(got) != 6 {
		t.Errorf("changed %v", got)
	}
	if _, err := editOp(d, mouseState(d).Key, map[string]any{"profile": 4, "buttons": map[string]string{"1": "mouse:right"}}); err == nil {
		t.Error("the only left click was rebound")
	}
}

// On a German desktop a button set to ctrl+z is stored as the key
// labelled Z, the US position of Y, and read back as ctrl+z.
func TestButtonKeysFollowTheLayout(t *testing.T) {
	d, mouse, _, _ := lightBenchIn(t, "de")
	key := mouseState(d).Key
	if _, err := editOp(d, key, map[string]any{"profile": 4, "buttons": map[string]string{"9": "key:ctrl+z"}}); err != nil {
		t.Fatal(err)
	}
	p, _ := onboard.ParseProfile(mouse.Sectors[0x0004], 11)
	if raw := p.Buttons[8].Raw; raw != [4]byte{0x80, 0x02, 0x01, 0x1C} {
		t.Errorf("stored % x, want ctrl and the usage of Y", raw)
	}
	waitFor(t, "the edit to show", func() bool {
		for _, prof := range mouseState(d).Onboard.Profiles {
			if prof.Sector == 4 {
				b := prof.Buttons[8]
				return b.ID == "key:ctrl+z" && b.Text == "Ctrl+Z"
			}
		}
		return false
	})
	if _, err := editOp(d, key, map[string]any{"profile": 4, "buttons": map[string]string{"9": "key:ctrl+ü"}}); err == nil {
		t.Error("a key that is not a letter or digit was bound")
	}
}

// A profile that is off cannot be selected, so the panel turns one on
// before an app rule or a click can use it, and can turn it off again,
// but not while it is the active one.
func TestTurnAProfileOnAndOff(t *testing.T) {
	b := newBench()
	f := fakedev.G502HeroAsFound()
	b.plug("/dev/hidraw6", f)
	d, _ := startWithStore(t, b)
	waitFor(t, "the mouse", probed(d, 1))
	key := mouseState(d).Key
	if _, err := editOp(d, key, map[string]any{"profile": 1, "only": true, "activate": true}); err != nil {
		t.Fatal(err)
	}
	enabled := func(sector uint16) bool {
		entries, err := onboard.ParseDirectory(f.Sectors[0])
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			if e.Sector == sector {
				return e.Enabled
			}
		}
		t.Fatalf("no profile %d", sector)
		return false
	}
	if enabled(2) {
		t.Fatal("profile 2 is still on")
	}
	if _, err := editOp(d, key, map[string]any{"profile": 2, "enabled": true}); err != nil {
		t.Fatal(err)
	}
	if !enabled(2) {
		t.Error("profile 2 was not turned on")
	}
	if cur, _ := f.State(); cur != 1 {
		t.Errorf("turning profile 2 on moved the mouse to profile %d", cur)
	}
	if _, err := editOp(d, key, map[string]any{"profile": 1, "enabled": false}); err == nil {
		t.Error("the active profile was turned off")
	}
	if _, err := editOp(d, key, map[string]any{"profile": 2, "enabled": false}); err != nil {
		t.Fatal(err)
	}
	if enabled(2) {
		t.Error("profile 2 was not turned off")
	}
}

// While another program that drives the devices runs, nothing is written
// to a mouse's memory; once it is gone, writing works again.
func TestOtherProgramsBlockWrites(t *testing.T) {
	b := newBench()
	f := fakedev.G502HeroAsFound()
	b.plug("/dev/hidraw6", f)
	dir, err := store.Open(filepath.Join(t.TempDir(), "logimarchy"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { dir.Close() })
	var mu sync.Mutex
	running := []string{"Solaar"}
	d := New(Options{Version: "test", Scan: b.scan, Open: b.open, PollEvery: time.Hour, Store: dir,
		Others: func() []string { mu.Lock(); defer mu.Unlock(); return append([]string(nil), running...) }})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { d.Run(ctx, nil, nil); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	waitFor(t, "the mouse", probed(d, 1))
	key := mouseState(d).Key
	writes := f.WriteCount()
	_, err = editOp(d, key, map[string]any{"profile": 4, "dpi": []int{400, 800}})
	if err == nil || !strings.Contains(err.Error(), "Solaar is running") {
		t.Errorf("an edit with Solaar running = %v", err)
	}
	if f.WriteCount() != writes {
		t.Error("something was written with Solaar running")
	}
	if st := d.Status(); len(st.Others) != 1 || st.Others[0] != "Solaar" {
		t.Errorf("the status names %v", st.Others)
	}
	mu.Lock()
	running = nil
	mu.Unlock()
	if _, err := editOp(d, key, map[string]any{"profile": 4, "dpi": []int{400, 800}}); err != nil {
		t.Errorf("with Solaar gone the edit failed: %v", err)
	}
}

func TestRunningOthersReadsProc(t *testing.T) {
	proc := t.TempDir()
	for pid, comm := range map[string]string{"12": "solaar\n", "34": "bash\n", "56": "ratbagd\n", "self": "solaar\n"} {
		os.MkdirAll(filepath.Join(proc, pid), 0o755)
		os.WriteFile(filepath.Join(proc, pid, "comm"), []byte(comm), 0o644)
	}
	if got := RunningOthers(proc); strings.Join(got, ",") != "Solaar,ratbagd (Piper)" {
		t.Errorf("RunningOthers = %v", got)
	}
}

// A mouse whose layout is not verified is written only once its owner
// accepts it, which is remembered for that model and layout, and shows as
// the device's tier.
func TestAcceptingAnUntestedMouseIsRemembered(t *testing.T) {
	saved := verifiedLayouts
	verifiedLayouts = map[string]string{}
	t.Cleanup(func() { verifiedLayouts = saved })
	b := newBench()
	f := fakedev.G502HeroAsFound()
	b.plug("/dev/hidraw6", f)
	d, dir := startWithStore(t, b)
	waitFor(t, "the mouse", probed(d, 1))
	key := mouseState(d).Key
	if tier := mouseState(d).Tier; tier != TierUntested {
		t.Errorf("tier %q, want untested", tier)
	}
	_, err := editOp(d, key, map[string]any{"profile": 4, "dpi": []int{400, 800}})
	if perr, ok := errors.AsType[*proto.Error](err); !ok || perr.Kind != "not_accepted" {
		t.Fatalf("an untested write = %v, want not_accepted", err)
	}
	if _, err := editOp(d, key, map[string]any{"profile": 4, "dpi": []int{400, 800}, "accept": true}); err != nil {
		t.Fatal(err)
	}
	if tier := mouseState(d).Tier; tier != TierAccepted {
		t.Errorf("tier %q after accepting, want accepted", tier)
	}
	// The next write needs no accept, and a daemon started later knows.
	if _, err := editOp(d, key, map[string]any{"profile": 4, "dpi": []int{400, 1600}}); err != nil {
		t.Errorf("a second write still asked: %v", err)
	}
	if ok, _ := dir.Exists(consentFile); !ok {
		t.Error("consent.json was not written")
	}
}

// A binding for the G-Shift layer goes to that layer and leaves the button's
// normal binding as it was.
func TestEditTheGShiftLayer(t *testing.T) {
	b := newBench()
	f := fakedev.G502HeroAsFound()
	b.plug("/dev/hidraw6", f)
	d, _ := startWithStore(t, b)
	waitFor(t, "the mouse", probed(d, 1))
	before, _ := onboard.ParseProfile(f.Sectors[0x0004], 11)
	if _, err := editOp(d, mouseState(d).Key, map[string]any{"profile": 4, "buttons": map[string]string{}, "gshift": map[string]string{"4": "key:ctrl+c"}}); err != nil {
		t.Fatal(err)
	}
	p, _ := onboard.ParseProfile(f.Sectors[0x0004], 11)
	if p.GShift[3].ID != "key:ctrl+c" {
		t.Errorf("G-Shift button 4 is %q", p.GShift[3].ID)
	}
	if p.Buttons[3].Raw != before.Buttons[3].Raw {
		t.Errorf("the normal binding changed from % x to % x", before.Buttons[3].Raw, p.Buttons[3].Raw)
	}
}
