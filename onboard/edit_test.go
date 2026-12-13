package onboard_test

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/karamble/logimarchy/fakedev"
	"github.com/karamble/logimarchy/hidpp"
	"github.com/karamble/logimarchy/onboard"
)

var heroLimits = onboard.Limits{MinDPI: 100, MaxDPI: 25600, DPIStep: 50, IntervalsMs: []int{1, 2, 4, 8}}

func intp(v int) *int { return &v }

// An edit touches the bytes it names and the checksum, and nothing else.
func TestApplyPatchesOnlyWhatItNames(t *testing.T) {
	old := fakedev.G502HeroAsFound().Sectors[0x0004]
	e := onboard.Edit{DPI: []int{800, 1600, 3200, 400}, ShiftDPI: intp(3), DefaultDPI: intp(1)}
	out, err := e.Apply(old, heroLimits)
	if err != nil {
		t.Fatal(err)
	}
	// Slots 1 to 4 (bytes 3 to 10), default and shift (1 and 2), checksum (254, 255).
	want := []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 254, 255}
	if got := onboard.Changed(old, out); !reflect.DeepEqual(got, want) {
		t.Errorf("changed offsets %v, want %v", got, want)
	}
	if !onboard.Valid(out) {
		t.Error("the edited sector fails its checksum")
	}
	p, _ := onboard.ParseProfile(out, 11)
	if !reflect.DeepEqual(p.DPI, []int{800, 1600, 3200, 400, 0}) || p.ShiftDPI != 3 || p.DefaultDPI != 1 {
		t.Errorf("decoded %v default %d shift %d", p.DPI, p.DefaultDPI, p.ShiftDPI)
	}
	if string(old) == string(out) || old[3] != 0x80 {
		t.Error("Apply modified the sector it was given")
	}
	// An edit that changes nothing produces the same bytes.
	same, err := onboard.Edit{}.Apply(old, heroLimits)
	if err != nil || string(same) != string(old) {
		t.Errorf("an empty edit changed %v (%v)", onboard.Changed(old, same), err)
	}
}

func TestApplyRefusesWhatTheDeviceCannotDo(t *testing.T) {
	old := fakedev.G502HeroAsFound().Sectors[0x0001]
	for name, e := range map[string]onboard.Edit{
		"too high":        {DPI: []int{26000}},
		"off the step":    {DPI: []int{825}},
		"zero":            {DPI: []int{0}},
		"six steps":       {DPI: []int{400, 800, 1200, 1600, 2000, 2400}},
		"no steps":        {DPI: []int{}},
		"shift past them": {DPI: []int{800, 1600}, ShiftDPI: intp(2)},
		"rate not given":  {ReportIntervalMs: intp(3)},
	} {
		if _, err := e.Apply(old, heroLimits); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// Fewer steps than before pull a default that pointed past them back to 0.
	out, err := onboard.Edit{DPI: []int{1000}}.Apply(fakedev.G502HeroAsFound().Sectors[0x0002], heroLimits)
	if err != nil {
		t.Fatal(err)
	}
	if p, _ := onboard.ParseProfile(out, 11); p.DefaultDPI != 0 {
		t.Errorf("default slot left at %d past the only step", p.DefaultDPI)
	}
}

func TestSetEnabled(t *testing.T) {
	dir := fakedev.G502HeroAsFound().Sectors[0x0000]
	out, err := onboard.SetEnabled(dir, map[uint16]bool{2: false, 3: false, 4: false, 5: false})
	if err != nil {
		t.Fatal(err)
	}
	entries, err := onboard.ParseDirectory(out)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.Enabled != (e.Sector == 1) {
			t.Errorf("sector %d enabled %v", e.Sector, e.Enabled)
		}
	}
	if _, err := onboard.SetEnabled(dir, map[uint16]bool{1: false, 2: false, 3: false, 4: false, 5: false}); err == nil {
		t.Error("every profile was switched off")
	}
	if _, err := onboard.SetEnabled(dir, map[uint16]bool{9: true}); err == nil {
		t.Error("a sector the directory does not name was accepted")
	}
}

func openWriter(t *testing.T, f *fakedev.Device) *hidpp.Device {
	t.Helper()
	d := hidpp.New(f.Pipe(), f.Reports, hidpp.Options{Allow: hidpp.ReadOnly.With(onboard.Control).With(onboard.Write)})
	t.Cleanup(func() { d.Close(); f.Close() })
	return d
}

func TestWriteVerified(t *testing.T) {
	f := fakedev.G502HeroAsFound()
	d := openWriter(t, f)
	ctx := context.Background()
	old := append([]byte(nil), f.Sectors[0x0005]...)
	edited, _ := onboard.Edit{DPI: []int{400, 800}}.Apply(old, heroLimits)

	wrote, err := onboard.WriteVerified(ctx, d, 0x0005, old, edited)
	if err != nil || !wrote || string(f.Sectors[0x0005]) != string(edited) {
		t.Fatalf("wrote %v, err %v", wrote, err)
	}
	// Writing what is already there sends nothing.
	before := f.Writes
	if wrote, err := onboard.WriteVerified(ctx, d, 0x0005, edited, edited); wrote || err != nil || f.Writes != before {
		t.Errorf("a no-op wrote: %v %v", wrote, err)
	}
	// Factory sectors are refused before anything is sent.
	if _, err := onboard.WriteVerified(ctx, d, 0x0101, f.Sectors[0x0101], edited); !errors.Is(err, onboard.ErrROM) {
		t.Errorf("a factory sector: %v", err)
	}
}

// Firmware that answers the end of a write with an error, but keeps the
// bytes, is judged by what reads back.
func TestWriteEndErrorWithTheBytesKept(t *testing.T) {
	f := fakedev.G502HeroAsFound()
	f.WriteEndError = true
	d := openWriter(t, f)
	old := append([]byte(nil), f.Sectors[0x0005]...)
	edited, _ := onboard.Edit{DPI: []int{1000}}.Apply(old, heroLimits)
	if _, err := onboard.WriteVerified(context.Background(), d, 0x0005, old, edited); err != nil {
		t.Fatalf("the kept bytes were not accepted: %v", err)
	}
}

// A write that reads back wrong is undone, and says so.
func TestCorruptWriteIsRolledBack(t *testing.T) {
	f := fakedev.G502HeroAsFound()
	f.CorruptWrites = 1
	d := openWriter(t, f)
	old := append([]byte(nil), f.Sectors[0x0005]...)
	edited, _ := onboard.Edit{DPI: []int{1000}}.Apply(old, heroLimits)
	_, err := onboard.WriteVerified(context.Background(), d, 0x0005, old, edited)
	we, ok := errors.AsType[*onboard.WriteError](err)
	if !ok || !we.Restored {
		t.Fatalf("got %v", err)
	}
	if string(f.Sectors[0x0005]) != string(old) {
		t.Error("the old bytes are not back")
	}
}

// When the second of two writes fails, the first is undone too, so the
// memory ends as it began.
func TestCommitIsAllOrNothing(t *testing.T) {
	f := fakedev.G502HeroAsFound()
	d := openWriter(t, f)
	p1 := append([]byte(nil), f.Sectors[0x0001]...)
	dir := append([]byte(nil), f.Sectors[0x0000]...)
	newP1, _ := onboard.Edit{DPI: []int{800, 1600, 3200}}.Apply(p1, heroLimits)
	newDir, _ := onboard.SetEnabled(dir, map[uint16]bool{2: false, 3: false, 4: false, 5: false})

	f.CorruptOnce = map[uint16]bool{0x0000: true}
	_, err := onboard.Commit(context.Background(), d, []onboard.Change{
		{Sector: 0x0001, Old: p1, New: newP1},
		{Sector: 0x0000, Old: dir, New: newDir},
	})
	if err == nil {
		t.Fatal("a failed write committed")
	}
	if string(f.Sectors[0x0001]) != string(p1) || string(f.Sectors[0x0000]) != string(dir) {
		t.Error("the memory did not end as it began")
	}

	written, err := onboard.Commit(context.Background(), d, []onboard.Change{
		{Sector: 0x0001, Old: p1, New: newP1},
		{Sector: 0x0000, Old: dir, New: newDir},
	})
	if err != nil || len(written) != 2 {
		t.Fatalf("written %v, err %v", written, err)
	}
}

// Without the write list, nothing can reach the memory.
func TestWritesNeedTheirOwnAllowlist(t *testing.T) {
	f := fakedev.G502HeroAsFound()
	d := openControl(t, f)
	old := append([]byte(nil), f.Sectors[0x0005]...)
	edited, _ := onboard.Edit{DPI: []int{1000}}.Apply(old, heroLimits)
	_, err := onboard.WriteVerified(context.Background(), d, 0x0005, old, edited)
	if _, ok := errors.AsType[*hidpp.NotAllowedError](err); !ok && !errors.As(err, new(*hidpp.NotAllowedError)) {
		t.Errorf("got %v", err)
	}
	if f.Writes != 0 {
		t.Error("a write reached the device")
	}
}

// The self-test on the development machine's mouse as found: it writes a
// spare profile, finds what reloads an active one, and leaves every sector
// as it was.
func TestSelfTestLeavesEverythingAsItWas(t *testing.T) {
	f := fakedev.G502HeroAsFound()
	d := openWriter(t, f)
	before := map[uint16]string{}
	for s, b := range f.Sectors {
		before[s] = string(b)
	}
	r, err := onboard.SelfTest(context.Background(), d, heroLimits)
	if err != nil {
		t.Fatal(err)
	}
	if !r.Passed || !r.Restored || r.Spare != 5 || len(r.Reload) == 0 {
		t.Fatalf("report %+v", r)
	}
	for s, b := range f.Sectors {
		if before[s] != string(b) {
			t.Errorf("sector %04x was left changed", s)
		}
	}
	if f.CurrentProfile != 4 || f.DPIIndex != 0 {
		t.Errorf("left on profile %d slot %d", f.CurrentProfile, f.DPIIndex)
	}
}

// A failure partway through still puts everything back.
func TestSelfTestRestoresAfterAFailure(t *testing.T) {
	f := fakedev.G502HeroAsFound()
	f.CorruptOnce = map[uint16]bool{0x0005: true}
	d := openWriter(t, f)
	before := string(f.Sectors[0x0005])
	r, err := onboard.SelfTest(context.Background(), d, heroLimits)
	if err != nil {
		t.Fatal(err)
	}
	if r.Passed || !r.Restored || string(f.Sectors[0x0005]) != before {
		t.Fatalf("report %+v", r)
	}
}

func TestActionsRoundTrip(t *testing.T) {
	for _, a := range onboard.Catalog() {
		raw, err := onboard.ParseAction(a.ID)
		if err != nil {
			t.Errorf("%s: %v", a.ID, err)
			continue
		}
		if back := onboard.ActionID(raw); back != a.ID {
			t.Errorf("%s encodes to % x, which reads back as %q", a.ID, raw, back)
		}
	}
	for _, bad := range []string{"mouse:sixth", "key:ctrl+", "key:hyper+x", "special:warp", "key:x+ctrl", "frob"} {
		if _, err := onboard.ParseAction(bad); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
	if raw, _ := onboard.ParseAction("key:ctrl+shift+t"); raw != [4]byte{0x80, 0x02, 0x03, 0x17} {
		t.Errorf("ctrl+shift+t is % x", raw)
	}
}

// Rebinding one button changes those four bytes and the checksum. Buttons
// given the action they already have keep their bytes, including the HERO's
// ff ff padding on firmware actions.
func TestApplyButtons(t *testing.T) {
	lim := heroLimits
	lim.Buttons = 11
	old := fakedev.G502HeroAsFound().Sectors[0x0004]
	e := onboard.Edit{Buttons: map[int]string{
		8: "key:f13",           // the profile button, now F13
		5: "special:dpi-shift", // already DPI shift, stored as 90 07 ff ff
	}}
	out, err := e.Apply(old, lim)
	if err != nil {
		t.Fatal(err)
	}
	want := []int{64, 65, 66, 67, 254, 255}
	if got := onboard.Changed(old, out); !reflect.DeepEqual(got, want) {
		t.Errorf("changed offsets %v, want %v", got, want)
	}
	if p, _ := onboard.ParseProfile(out, 11); p.Buttons[8].Text != "F13" || p.Buttons[5].Raw != [4]byte{0x90, 0x07, 0xFF, 0xFF} {
		t.Errorf("button 9 %q, button 6 % x", p.Buttons[8].Text, p.Buttons[5].Raw)
	}
}

func TestApplyKeepsALeftClick(t *testing.T) {
	lim := heroLimits
	lim.Buttons = 11
	old := fakedev.G502HeroAsFound().Sectors[0x0001]
	if _, err := (onboard.Edit{Buttons: map[int]string{0: "mouse:right"}}).Apply(old, lim); err == nil {
		t.Error("the only left click was rebound")
	}
	// Moving it to another button is fine.
	if _, err := (onboard.Edit{Buttons: map[int]string{0: "mouse:right", 8: "mouse:left"}}).Apply(old, lim); err != nil {
		t.Errorf("moving left click: %v", err)
	}
	if _, err := (onboard.Edit{Buttons: map[int]string{11: "mouse:left"}}).Apply(old, lim); err == nil {
		t.Error("a twelfth button on an eleven-button mouse was accepted")
	}
}
