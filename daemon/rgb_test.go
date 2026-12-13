package daemon

import (
	"context"
	"encoding/json"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/karamble/logimarchy/fakedev"
	"github.com/karamble/logimarchy/store"
)

// A keyboard lit through 0x8071, 0x8081 and 0x8040: its cluster takes the
// chosen effect once the helper has taken the lighting over, its keys
// their colours over a static effect, its brightness a value in range; its
// lighting is not kept in its memory, and it is handed back when the
// helper stops.
func TestNewerKeyboardLighting(t *testing.T) {
	b := newBench()
	kbd := fakedev.RGBKeyboard()
	b.plug("/dev/hidraw5", kbd)
	dir, err := store.Open(filepath.Join(t.TempDir(), "logimarchy"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { dir.Close() })
	d := New(Options{Version: "test", Scan: b.scan, Open: b.open, PollEvery: time.Hour, ThemeDir: t.TempDir(), Store: dir})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { d.Run(ctx, nil, nil); close(done) }()
	stop := sync.OnceFunc(func() { cancel(); <-done })
	t.Cleanup(stop)
	waitFor(t, "the keyboard", probed(d, 1))
	dev := d.Status().Devices[0]
	if len(dev.Lighting) != 1 || dev.Lighting[0].Feature != "0x8071" || dev.Brightness == nil || dev.PerKey == nil || !dev.PerKey.V2 {
		t.Fatalf("probed %+v", dev.Device)
	}

	op(t, d, "lighting.set", map[string]any{"device": dev.Key, "source": "manual", "manual": map[string]any{"effect": "wave", "direction": "left"}})
	if e := kbd.ZoneEffect(0); len(e) != 12 || e[0] != 4 || e[2] != 0xFF || e[10] != 6 {
		t.Errorf("cluster 0 got % x, want the saturated wave going left", e)
	}
	if kbd.SWControl[0] != 0x03 {
		t.Errorf("software control %x", kbd.SWControl)
	}

	op(t, d, "keys.set", map[string]any{"base": "#102030", "colors": map[string]string{"1:1a": "#ff0000"}})
	if kbd.ZoneColors[0x1A-3] != [3]byte{0xFF, 0, 0} || kbd.ZoneColors[1] != [3]byte{0x10, 0x20, 0x30} || kbd.FramesV2 == 0 {
		t.Errorf("W %x, A %x, frames %d", kbd.ZoneColors[0x1A-3], kbd.ZoneColors[1], kbd.FramesV2)
	}
	if e := kbd.ZoneEffect(0); e[0] != 1 || e[1] != 0x10 || e[2] != 0x20 || e[3] != 0x30 {
		t.Errorf("under the keys cluster 0 got % x, want static in the base colour", e)
	}

	op(t, d, "lighting.brightness", map[string]any{"device": dev.Key, "value": 40})
	if kbd.Brightness[2] != 40 {
		t.Errorf("brightness %d", kbd.Brightness[2])
	}
	raw, _ := json.Marshal(map[string]any{"device": dev.Key, "value": 400})
	if _, err := d.Dispatch(context.Background(), "lighting.brightness", raw); err == nil {
		t.Error("a brightness past the range was sent")
	}
	raw, _ = json.Marshal(map[string]any{"device": dev.Key})
	if _, err := d.Dispatch(context.Background(), "lighting.save", raw); err == nil {
		t.Error("an 0x8071 effect was kept in memory")
	}

	stop()
	if kbd.SWControl != [2]byte{} {
		t.Errorf("the lighting was not handed back: %x", kbd.SWControl)
	}
}
