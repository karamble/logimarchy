package onboard_test

import (
	"context"
	"reflect"
	"testing"

	"github.com/karamble/logimarchy/fakedev"
	"github.com/karamble/logimarchy/hidpp"
	"github.com/karamble/logimarchy/onboard"
)

// The profiles G HUB left on the development machine's mouse, decoded.
func TestReadProfilesAsFound(t *testing.T) {
	f := fakedev.G502HeroAsFound()
	d := open(t, f)
	desc, err := onboard.ReadDescription(context.Background(), d)
	if err != nil {
		t.Fatal(err)
	}
	profiles, err := onboard.ReadProfiles(context.Background(), d, desc)
	if err != nil {
		t.Fatal(err)
	}
	if len(profiles) != 5 {
		t.Fatalf("got %d profiles", len(profiles))
	}
	p1, p3, p4 := profiles[0], profiles[2], profiles[3]
	if !reflect.DeepEqual(p1.DPI, []int{1250, 2000, 3200, 6400, 0}) || p1.Name != "PROFILE_NAME_DEFAULT" {
		t.Errorf("profile 1: %v %q", p1.DPI, p1.Name)
	}
	// The active profile: one step, and the shift slot on that same step.
	if slots, values := p4.Steps(); !reflect.DeepEqual(values, []int{3200}) || !reflect.DeepEqual(slots, []int{0}) || p4.ShiftDPI != 0 {
		t.Errorf("profile 4 steps %v %v shift %d", slots, values, p4.ShiftDPI)
	}
	if !p4.ChecksumValid || !p4.Enabled || p4.Sector != 4 {
		t.Errorf("profile 4: %+v", p4)
	}
	want := []string{"left click", "right click", "middle click", "back", "forward", "DPI shift", "DPI down", "DPI up", "cycle profiles", "wheel right", "wheel left"}
	for i, w := range want {
		if p4.Buttons[i].Text != w {
			t.Errorf("profile 4 button %d is %q, want %q", i+1, p4.Buttons[i].Text, w)
		}
	}
	// Profile 3 binds copy and paste where the others have DPI buttons.
	if p3.Buttons[6].Text != "Ctrl+C" || p3.Buttons[7].Text != "Ctrl+V" || p3.Buttons[5].Text != "G-Shift" {
		t.Errorf("profile 3 buttons 6 to 8: %q %q %q", p3.Buttons[5].Text, p3.Buttons[6].Text, p3.Buttons[7].Text)
	}
	if p4.GShift[0].Kind != "unassigned" {
		t.Errorf("profile 4 G-Shift layer: %+v", p4.GShift[0])
	}
}

func TestReadProfilesOfANeverSetUpMouse(t *testing.T) {
	f := fakedev.G502Hero()
	d := open(t, f)
	desc, _ := onboard.ReadDescription(context.Background(), d)
	profiles, err := onboard.ReadProfiles(context.Background(), d, desc)
	if err != nil || len(profiles) != 0 {
		t.Errorf("got %d profiles, %v", len(profiles), err)
	}
}

func TestParseBinding(t *testing.T) {
	for _, tc := range []struct {
		raw  []byte
		text string
	}{
		{[]byte{0x80, 0x01, 0x00, 0x01}, "left click"},
		{[]byte{0x80, 0x02, 0x03, 0x17}, "Ctrl+Shift+T"},
		{[]byte{0x80, 0x02, 0x01, 0x3D}, "Ctrl+F4"},
		{[]byte{0x80, 0x02, 0x00, 0x68}, "F13"},
		{[]byte{0x90, 0x07, 0xFF, 0xFF}, "DPI shift"},
		{[]byte{0x90, 0x07, 0x00, 0x00}, "DPI shift"},
		{[]byte{0x80, 0x00, 0xFF, 0xFF}, "disabled"},
		{[]byte{0xFF, 0xFF, 0xFF, 0xFF}, "unassigned"},
	} {
		if got := onboard.ParseBinding(tc.raw).Text; got != tc.text {
			t.Errorf("% x: got %q, want %q", tc.raw, got, tc.text)
		}
	}
}

func openControl(t *testing.T, f *fakedev.Device) *hidpp.Device {
	t.Helper()
	d := hidpp.New(f.Pipe(), f.Reports, hidpp.Options{Allow: hidpp.ReadOnly.With(onboard.Control)})
	t.Cleanup(func() { d.Close(); f.Close() })
	return d
}

func TestSelectProfileAndDPI(t *testing.T) {
	f := fakedev.G502HeroAsFound()
	d := openControl(t, f)
	ctx := context.Background()
	if err := onboard.SelectProfile(ctx, d, 1); err != nil {
		t.Fatal(err)
	}
	if err := onboard.SelectDPIIndex(ctx, d, 2); err != nil {
		t.Fatal(err)
	}
	if p, _ := onboard.ReadCurrentProfile(ctx, d); p != 1 {
		t.Errorf("profile %d", p)
	}
	if i, _ := onboard.ReadDPIIndex(ctx, d); i != 2 {
		t.Errorf("dpi index %d", i)
	}
	if err := onboard.SelectDPIIndex(ctx, d, 7); err == nil {
		t.Error("slot 7 was accepted")
	}
	// The control calls are not on the read-only list.
	ro := open(t, fakedev.G502HeroAsFound())
	if err := onboard.SelectProfile(ctx, ro, 1); err == nil {
		t.Error("the read-only list let a profile switch through")
	}
}

func TestParseEvent(t *testing.T) {
	if e, ok := onboard.ParseEvent(0, []byte{0x00, 0x04}); !ok || e.ProfileSector != 4 || e.DPIIndex != -1 {
		t.Errorf("profile event %+v", e)
	}
	if e, ok := onboard.ParseEvent(1, []byte{2}); !ok || e.DPIIndex != 2 {
		t.Errorf("dpi event %+v", e)
	}
	if _, ok := onboard.ParseEvent(5, []byte{1}); ok {
		t.Error("an unknown event decoded")
	}
}
