package backup

import (
	"context"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/karamble/logimarchy/fakedev"
	"github.com/karamble/logimarchy/hidpp"
	"github.com/karamble/logimarchy/store"
)

func take(t *testing.T, f *fakedev.Device, now time.Time) *Backup {
	t.Helper()
	d := hidpp.New(f.Pipe(), f.Reports, hidpp.Options{Allow: hidpp.ReadOnly, Timeout: 500 * time.Millisecond})
	defer func() { d.Close(); f.Close() }()
	b, err := Take(context.Background(), d, Device{ID: "046d:c08b", Name: "G502 HERO", UnitID: "01020304"}, "manual", now)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// The mouse as G HUB left it: the directory and five profiles written and
// valid, the ten sectors past them zeroed, and six factory sectors, which
// carry no checksum and are not judged by one.
func TestTakeRecordsEverySectorAsIs(t *testing.T) {
	now := time.Now()
	b := take(t, fakedev.G502HeroAsFound(), now)

	if b.Mode != "onboard" || b.CurrentProfile != 4 || b.Description.Layout() != "(1,2)" {
		t.Errorf("state %s %d %s", b.Mode, b.CurrentProfile, b.Description.Layout())
	}
	if got := len(b.Sectors); got != 22 {
		t.Errorf("held %d sectors, want 22: %v", got, b.SectorList())
	}
	if len(b.Blank) != 0 || len(b.Empty) != 10 || len(b.Factory) != 6 || len(b.Invalid) != 0 {
		t.Errorf("blank %v empty %v factory %v invalid %v", b.Blank, b.Empty, b.Factory, b.Invalid)
	}
	if b.Refused != nil {
		t.Errorf("refused %v", b.Refused)
	}
	created, err := time.Parse(time.RFC3339, b.Created)
	if err != nil || !created.Equal(now.Truncate(time.Millisecond)) {
		t.Errorf("created %s (%v), want %s to the millisecond", b.Created, err, now.UTC())
	}
}

func TestTakeOfANeverSetUpMouse(t *testing.T) {
	b := take(t, fakedev.G502Hero(), time.Now())
	if b.Mode != "host" || len(b.Blank) != 16 || len(b.Factory) != 6 {
		t.Errorf("mode %s blank %d factory %d", b.Mode, len(b.Blank), len(b.Factory))
	}
}

// A sector the device refuses is recorded and does not abort the backup.
func TestTakeRecordsARefusedSector(t *testing.T) {
	f := fakedev.G502HeroAsFound()
	delete(f.Sectors, 0x0009)
	b := take(t, f, time.Now())
	if len(b.Refused) != 1 || b.Refused["0009"] == "" || len(b.Sectors) != 21 {
		t.Errorf("refused %v, held %d", b.Refused, len(b.Sectors))
	}
}

// A damaged sector is kept as read and flagged, not dropped or repaired.
func TestTakeFlagsADamagedSector(t *testing.T) {
	f := fakedev.G502HeroAsFound()
	f.Sectors[0x0002][40] ^= 0x55
	b := take(t, f, time.Now())
	if len(b.Invalid) != 1 || b.Invalid[0] != "0002" {
		t.Errorf("invalid %v", b.Invalid)
	}
}

// Two backups of an unchanged device hold the same bytes, and saving both
// keeps both.
func TestTwoBackupsMatchAndBothAreKept(t *testing.T) {
	now := time.Now()
	first := take(t, fakedev.G502HeroAsFound(), now)
	second := take(t, fakedev.G502HeroAsFound(), now.Add(time.Second))
	if !maps.Equal(first.Digests(), second.Digests()) {
		t.Fatal("the same device gave two different backups")
	}

	d, err := store.Open(filepath.Join(t.TempDir(), "logimarchy"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	p1, err := first.Save(d)
	if err != nil {
		t.Fatal(err)
	}
	p2, err := second.Save(d)
	if err != nil {
		t.Fatal(err)
	}
	if p1 == p2 {
		t.Fatal("two backups were saved under one name")
	}
	if filepath.Dir(p1) != filepath.Join(d.Path(), "backups", "046dc08b-01020304") {
		t.Errorf("saved under %s", filepath.Dir(p1))
	}
	info, err := os.Stat(p1)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("mode %v, %v", info.Mode(), err)
	}
	raw, _ := os.ReadFile(p1)
	var back Backup
	if err := json.Unmarshal(raw, &back); err != nil || back.Format != Format || len(back.Sectors) != 22 {
		t.Errorf("round trip: %v %+v", err, back.Format)
	}
	// The same backup saved again collides and is refused, never overwritten.
	if _, err := first.Save(d); err == nil {
		t.Error("a backup replaced an earlier one")
	}
}

// Nothing in a backup is written to the device: the whole run stays inside
// the read-only allowlist.
func TestTakeOnlyReads(t *testing.T) {
	f := fakedev.G502Hero()
	take(t, f, time.Now())
	for _, c := range f.Requests() {
		if !hidpp.ReadOnly.Permits(c.Feature, c.Function) {
			t.Errorf("the backup sent feature %04x function %d", c.Feature, c.Function)
		}
	}
}
