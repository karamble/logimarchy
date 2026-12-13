package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"path"
	"strings"
	"testing"

	"github.com/karamble/logimarchy/backup"
	"github.com/karamble/logimarchy/fakedev"
)

func restoreOp(t *testing.T, d *Daemon, op string, a map[string]any) (RestoreResult, error) {
	t.Helper()
	raw, _ := json.Marshal(a)
	res, err := d.Dispatch(context.Background(), op, raw)
	if err != nil {
		return RestoreResult{}, err
	}
	return res.(RestoreResult), nil
}

// An edit is undone byte for byte, and undoing the undo brings it back.
func TestUndoAnEdit(t *testing.T) {
	b := newBench()
	f := fakedev.G502HeroAsFound()
	b.plug("/dev/hidraw6", f)
	d, _ := startWithStore(t, b)
	waitFor(t, "the mouse", probed(d, 1))
	key := mouseState(d).Key
	if _, err := restoreOp(t, d, "mouse.undo", map[string]any{"device": key}); err == nil {
		t.Error("undo with nothing written succeeded")
	}
	before := append([]byte(nil), f.Sectors[0x0004]...)
	if _, err := editOp(d, key, map[string]any{"profile": 4, "dpi": []int{400, 800, 1600}}); err != nil {
		t.Fatal(err)
	}
	edited := append([]byte(nil), f.Sectors[0x0004]...)
	if bytes.Equal(before, edited) {
		t.Fatal("the edit changed nothing")
	}

	res, err := restoreOp(t, d, "mouse.undo", map[string]any{"device": key})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(f.Sectors[0x0004], before) {
		t.Error("undo did not put profile 4 back")
	}
	if len(res.Written) != 1 || res.Written[0] != "0004" || res.Backup == "" {
		t.Errorf("undo reported %+v", res)
	}
	if _, err := restoreOp(t, d, "mouse.undo", map[string]any{"device": key}); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(f.Sectors[0x0004], edited) {
		t.Error("undoing the undo did not bring the edit back")
	}

	list, err := d.Dispatch(context.Background(), "mouse.backups", []byte(`{"device":"`+key+`"}`))
	if err != nil {
		t.Fatal(err)
	}
	views := list.([]BackupView)
	if len(views) < 3 || views[0].Reason != "before-restore" {
		t.Errorf("backups %+v, want the newest before-restore first", views)
	}
}

func TestRestoreRefusesWhatIsNotThisDevicesBackup(t *testing.T) {
	b := newBench()
	f := fakedev.G502HeroAsFound()
	b.plug("/dev/hidraw6", f)
	d, dir := startWithStore(t, b)
	waitFor(t, "the mouse", probed(d, 1))
	p := mouseState(d)
	for _, name := range []string{"", "../../lighting.json", "a/b.json", "nope.json"} {
		if _, err := restoreOp(t, d, "mouse.restore", map[string]any{"device": p.Key, "backup": name}); err == nil {
			t.Errorf("restoring %q succeeded", name)
		}
	}
	// A backup filed under this device that was taken from another.
	other := backup.Backup{Format: backup.Format, Created: "x", Device: backup.Device{ID: "046d:c08b", UnitID: "00000000"}, Sectors: map[string]string{}}
	data, _ := json.Marshal(other)
	folder := backup.Dir(p.Node.USBID, p.Info.UnitID)
	dir.MkdirAll(folder)
	if err := dir.Create(path.Join(folder, "20200101T000000.000Z-planted.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := restoreOp(t, d, "mouse.restore", map[string]any{"device": p.Key, "backup": "20200101T000000.000Z-planted.json"})
	if err == nil || !strings.Contains(err.Error(), "not of this device") {
		t.Errorf("restoring another device's backup = %v", err)
	}
}
