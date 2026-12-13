package onboard_test

import (
	"context"
	"testing"
	"time"

	"github.com/karamble/logimarchy/fakedev"
	"github.com/karamble/logimarchy/hidpp"
	"github.com/karamble/logimarchy/onboard"
)

// The check value of CRC-16/CCITT-FALSE.
func TestCRCCheckValue(t *testing.T) {
	if got := onboard.CRC([]byte("123456789")); got != 0x29B1 {
		t.Fatalf("got %04x, want 29b1", got)
	}
}

func TestParseDescriptionOfAHero(t *testing.T) {
	d, err := onboard.ParseDescription(fakedev.G502Hero().Description)
	if err != nil {
		t.Fatal(err)
	}
	if d.Layout() != "(1,2)" || d.ProfileCount != 5 || d.ButtonCount != 11 || d.SectorSize != 256 {
		t.Errorf("got %+v", d)
	}
	if _, err := onboard.ParseDescription([]byte{1, 2, 3}); err == nil {
		t.Error("a short description was accepted")
	}
	if _, err := onboard.ParseDescription([]byte{1, 2, 1, 5, 5, 11, 16, 0, 4, 0, 0}); err == nil {
		t.Error("a 4 byte sector was accepted")
	}
}

func open(t *testing.T, f *fakedev.Device) *hidpp.Device {
	t.Helper()
	d := hidpp.New(f.Pipe(), f.Reports, hidpp.Options{Allow: hidpp.ReadOnly, Timeout: 500 * time.Millisecond})
	t.Cleanup(func() { d.Close(); f.Close() })
	return d
}

func TestReadSectorReadsAWholeProfile(t *testing.T) {
	f := fakedev.G502HeroAsFound()
	d := open(t, f)
	got, err := onboard.ReadSector(context.Background(), d, 0x0004, 256)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(f.Sectors[0x0004]) {
		t.Fatal("the sector read back differs from the device's")
	}
	if !onboard.Valid(got) {
		t.Error("a profile G HUB wrote failed its checksum")
	}
}

// Other G mice use 255-byte sectors: sixteen requests, the last starting at
// 239 so it never runs past the end, which the firmware refuses.
func TestReadSectorClampsTheLastRead(t *testing.T) {
	f := fakedev.G502HeroAsFound()
	f.SectorSize = 255
	f.Sectors[0x0004] = f.Sectors[0x0004][:255]
	d := open(t, f)
	got, err := onboard.ReadSector(context.Background(), d, 0x0004, 255)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(f.Sectors[0x0004]) {
		t.Fatal("the sector read back differs from the device's")
	}
	var offsets []int
	for _, c := range f.Requests() {
		if c.Feature == onboard.Feature && c.Function == 5 {
			offsets = append(offsets, int(c.Params[2])<<8|int(c.Params[3]))
		}
	}
	if len(offsets) != 16 || offsets[15] != 239 {
		t.Errorf("read offsets %v", offsets)
	}
}

func TestStateOfAMouseLeftInHostMode(t *testing.T) {
	f := fakedev.G502Hero()
	d := open(t, f)
	ctx := context.Background()
	mode, err := onboard.ReadMode(ctx, d)
	if err != nil || mode != onboard.ModeHost || onboard.ModeName(mode) != "host" {
		t.Fatalf("mode %d, %v", mode, err)
	}
	if p, err := onboard.ReadCurrentProfile(ctx, d); err != nil || p != 1 {
		t.Errorf("profile %d, %v", p, err)
	}
	if i, err := onboard.ReadDPIIndex(ctx, d); err != nil || i != 1 {
		t.Errorf("dpi index %d, %v", i, err)
	}
	dir, err := onboard.ReadSector(ctx, d, 0x0000, 256)
	if err != nil {
		t.Fatal(err)
	}
	if !onboard.Blank(dir) {
		t.Error("the never-written directory is not blank")
	}
	// The factory directory carries no checksum and still parses.
	rom, err := onboard.ReadSector(ctx, d, onboard.ROMBase, 256)
	if err != nil {
		t.Fatal(err)
	}
	if onboard.Valid(rom) {
		t.Error("the factory directory has a checksum after all; the capture changed")
	}
	entries, err := onboard.ParseROMDirectory(rom)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 5 || entries[0].Sector != 0x0101 || !entries[4].Enabled {
		t.Errorf("rom directory %+v", entries)
	}
}

// The mouse as G HUB left it: five enabled profiles, the fourth active, and
// that one holding a single DPI step, which is why its DPI buttons seemed to
// do nothing.
func TestTheMouseAsFound(t *testing.T) {
	f := fakedev.G502HeroAsFound()
	d := open(t, f)
	ctx := context.Background()
	if mode, _ := onboard.ReadMode(ctx, d); mode != onboard.ModeOnboard {
		t.Errorf("mode %d", mode)
	}
	if p, _ := onboard.ReadCurrentProfile(ctx, d); p != 4 {
		t.Errorf("profile %d", p)
	}
	dir, err := onboard.ReadSector(ctx, d, 0x0000, 256)
	if err != nil {
		t.Fatal(err)
	}
	entries, err := onboard.ParseDirectory(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 5 || entries[3].Sector != 0x0004 || !entries[3].Enabled {
		t.Errorf("directory %+v", entries)
	}
	p4 := f.Sectors[0x0004]
	dpi := func(i int) int { return int(p4[3+2*i]) | int(p4[4+2*i])<<8 }
	if dpi(0) != 3200 || dpi(1) != 0 {
		t.Errorf("profile 4 DPI steps start %d, %d", dpi(0), dpi(1))
	}
}

func TestParseDirectoryRejectsDamage(t *testing.T) {
	dir := append([]byte(nil), fakedev.G502HeroAsFound().Sectors[0x0000]...)
	if _, err := onboard.ParseDirectory(dir); err != nil {
		t.Fatalf("the real directory does not parse: %v", err)
	}
	dir[0] ^= 1
	if _, err := onboard.ParseDirectory(dir); err == nil {
		t.Error("a directory with a bad checksum was parsed")
	}
}
