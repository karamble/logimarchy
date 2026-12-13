package daemon

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/karamble/logimarchy/fakedev"
	"github.com/karamble/logimarchy/macro"
	"github.com/karamble/logimarchy/onboard"
	"github.com/karamble/logimarchy/store"
	"github.com/karamble/logimarchy/xkb"
)

// lightBench runs a daemon with the mouse and the keyboard and a theme
// directory whose keyboard colour the test controls.
func lightBench(t *testing.T) (*Daemon, *fakedev.Device, *fakedev.Device, string) {
	t.Helper()
	return lightBenchIn(t, "")
}

// testKeymaps reads layouts from the trimmed XKB data in testdata, so a
// test does not depend on the machine's.
func testKeymaps(n xkb.Names) (*xkb.Keymap, error) {
	return xkb.Load([]string{filepath.Join("..", "testdata", "xkb")}, n)
}

// lightBenchIn is lightBench on a desktop whose keyboard layout is layout,
// or an unknown one when it is empty.
func lightBenchIn(t *testing.T, layout string) (*Daemon, *fakedev.Device, *fakedev.Device, string) {
	t.Helper()
	theme := t.TempDir()
	os.WriteFile(filepath.Join(theme, "keyboard.rgb"), []byte("ff00ff\n"), 0o644)
	b := newBench()
	mouse, kbd := fakedev.G502HeroAsFound(), fakedev.GProKeyboard()
	b.plug("/dev/hidraw6", mouse)
	b.plug("/dev/hidraw4", kbd)
	dir, err := store.Open(filepath.Join(t.TempDir(), "logimarchy"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { dir.Close() })
	hw := macro.Hardware{Keymap: testKeymaps}
	if layout != "" {
		hw.Layout = func(context.Context) (xkb.Names, error) { return xkb.Names{Layout: layout}, nil }
	}
	d := New(Options{Version: "test", Scan: b.scan, Open: b.open, PollEvery: time.Hour, Store: dir, ThemeDir: theme, Macros: hw})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { d.Run(ctx, nil, nil); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	waitFor(t, "both devices", probed(d, 2))
	return d, mouse, kbd, theme
}

func op(t *testing.T, d *Daemon, name string, args any) any {
	t.Helper()
	raw, _ := json.Marshal(args)
	res, err := d.Dispatch(context.Background(), name, raw)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return res
}

// zone returns the colour and persist flag last set on a zone.
func zone(f *fakedev.Device, z int) (string, byte) {
	e := f.ZoneEffect(z)
	if len(e) < 12 {
		return "", 0
	}
	return hex.EncodeToString(e[1:4]), e[11]
}

func TestNothingIsLitUntilChosen(t *testing.T) {
	_, mouse, kbd, _ := lightBench(t)
	if c, _ := zone(mouse, 1); c != "" {
		t.Errorf("the mouse logo was set to %s before anything was chosen", c)
	}
	if c, _ := zone(kbd, 0); c != "" {
		t.Errorf("the keys were set to %s before anything was chosen", c)
	}
}

// Following the theme lights every zone of both devices in the theme's
// keyboard colour, for now only, and follows the next theme.
func TestFollowTheTheme(t *testing.T) {
	d, mouse, kbd, theme := lightBench(t)
	op(t, d, "lighting.set", map[string]any{"source": "theme"})
	for _, f := range []*fakedev.Device{mouse, kbd} {
		for z := range 2 {
			if c, persist := zone(f, z); c != "ff00ff" || persist != 0 {
				t.Errorf("%s zone %d: %s persist %d", f.Name, z, c, persist)
			}
		}
	}
	if mouse.WriteCount() != 0 {
		t.Error("following the theme wrote the mouse's memory")
	}

	os.WriteFile(filepath.Join(theme, "keyboard.rgb"), []byte("00ff88\n"), 0o644)
	op(t, d, "theme.changed", map[string]any{})
	if c, _ := zone(kbd, 0); c != "00ff88" {
		t.Errorf("the keys did not follow the theme: %s", c)
	}

	// Loading a profile re-applies its own LED blocks, so the daemon lights
	// the mouse again afterwards.
	op(t, d, "mouse.profile.select", map[string]any{"device": mouseState(d).Key, "profile": 1})
	waitFor(t, "the logo to be lit again", func() bool { c, _ := zone(mouse, 1); return c == "00ff88" })
}

// A theme without a keyboard colour falls back to its accent.
func TestThemeColourFallsBackToTheAccent(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "colors.toml"), []byte("foreground = \"#ffffff\"\naccent = \"#7AA2F7\"\n"), 0o644)
	if c, err := themeColor(dir); err != nil || c != "#7aa2f7" {
		t.Errorf("got %q %v", c, err)
	}
	if _, err := themeColor(t.TempDir()); err == nil {
		t.Error("an empty theme gave a colour")
	}
}

// Saving keeps the keyboard's lighting in its own memory and writes the
// mouse's into the active profile's LED blocks, logo block first.
func TestSaveLightingToTheDevices(t *testing.T) {
	d, mouse, kbd, _ := lightBench(t)
	op(t, d, "lighting.set", map[string]any{"source": "manual", "manual": map[string]any{"effect": "static", "color": "#00aaff"}})
	op(t, d, "lighting.save", map[string]any{})
	if c, persist := zone(kbd, 0); c != "00aaff" || persist != 1 {
		t.Errorf("keys: %s persist %d", c, persist)
	}
	p4 := mouse.Sectors[0x0004]
	if got := hex.EncodeToString(p4[208:219]); got != "0100aaff00000000000000" {
		t.Errorf("logo block %s", got)
	}
	if got := hex.EncodeToString(p4[219:230]); got != "0100aaff00000000000000" {
		t.Errorf("DPI indicator block %s", got)
	}
	if !onboard.Valid(p4) {
		t.Error("the profile fails its checksum")
	}
}

func TestLightingSetRefusesNonsense(t *testing.T) {
	d, _, _, _ := lightBench(t)
	for _, a := range []map[string]any{
		{"source": "disco"},
		{"source": "manual", "manual": map[string]any{"effect": "static"}},
		{"source": "theme", "effect": "wave"},
	} {
		raw, _ := json.Marshal(a)
		if _, err := d.Dispatch(context.Background(), "lighting.set", raw); err == nil {
			t.Errorf("%v was accepted", a)
		}
	}
}

// A per-key layout: every key in the theme's colour and WASD in red, shown
// over the zone effect, following the theme, and gone again when cleared.
func TestPerKeyLayout(t *testing.T) {
	d, _, kbd, theme := lightBench(t)
	key := ""
	for _, dev := range d.Status().Devices {
		if dev.PerKey != nil {
			key = dev.Key
		}
	}
	if key == "" {
		t.Fatal("the keyboard's per-key lighting was not probed")
	}
	layout := op(t, d, "keys.layout", map[string]any{"device": key}).(map[string]any)
	if rows := layout["rows"].([][]map[string]any); len(rows) != 7 {
		t.Fatalf("%d rows", len(rows))
	}

	wasd := map[string]string{"1:1a": "#ff0000", "1:04": "#ff0000", "1:16": "#ff0000", "1:07": "#ff0000"}
	op(t, d, "keys.set", map[string]any{"base": "theme", "colors": wasd})
	if c := kbd.KeyColor(0x0001, 0x1A); c != [3]byte{0xFF, 0, 0} {
		t.Errorf("W is %v", c)
	}
	if c := kbd.KeyColor(0x0001, 0x14); c != [3]byte{0xFF, 0, 0xFF} {
		t.Errorf("Q is %v, want the theme's magenta", c)
	}
	if c := kbd.KeyColor(0x0010, 1); c != [3]byte{0xFF, 0, 0xFF} {
		t.Errorf("the logo is %v", c)
	}

	// A layout on the theme base follows a theme switch on its own, with no
	// zone source set.
	os.WriteFile(filepath.Join(theme, "keyboard.rgb"), []byte("00ff88\n"), 0o644)
	op(t, d, "theme.changed", map[string]any{})
	if c := kbd.KeyColor(0x0001, 0x14); c != [3]byte{0, 0xFF, 0x88} {
		t.Errorf("Q is %v after the theme changed", c)
	}
	// Choosing a zone source keeps the layout.
	op(t, d, "lighting.set", map[string]any{"source": "theme"})
	if c := kbd.KeyColor(0x0001, 0x14); c != [3]byte{0, 0xFF, 0x88} {
		t.Errorf("Q is %v after the theme changed", c)
	}
	if c := kbd.KeyColor(0x0001, 0x1A); c != [3]byte{0xFF, 0, 0} {
		t.Errorf("W lost its own colour: %v", c)
	}

	op(t, d, "keys.clear", map[string]any{})
	if c, _ := zone(kbd, 0); c != "00ff88" {
		t.Errorf("the keys zone is %s after clearing", c)
	}
}

func TestKeysSetRefusesNonsense(t *testing.T) {
	d, _, _, _ := lightBench(t)
	for _, a := range []map[string]any{
		{"base": "pink"},
		{"base": "#ff0000", "colors": map[string]string{"1:1a": "red"}},
	} {
		raw, _ := json.Marshal(a)
		if _, err := d.Dispatch(context.Background(), "keys.set", raw); err == nil {
			t.Errorf("%v was accepted", a)
		}
	}
}

// The keyboard is drawn with the labels of the desktop's layout: on a
// German one Z and Y trade places, the umlauts appear, and right Alt is
// AltGr. The logo is the top row.
func TestKeyLabelsFollowTheLayout(t *testing.T) {
	for _, tc := range []struct {
		xkb  string
		want map[string]string
	}{
		{"de", map[string]string{"1:1d": "Y", "1:1c": "Z", "1:2f": "Ü", "1:33": "Ö", "1:34": "Ä", "1:2d": "ß", "1:35": "^", "1:e6": "AltGr", "1:28": "Enter", "10:01": "Logo"}},
		{"us", map[string]string{"1:1d": "Z", "1:1c": "Y", "1:2f": "[", "1:e6": "Alt"}},
	} {
		t.Run(tc.xkb, func(t *testing.T) {
			d, _, _, _ := lightBenchIn(t, tc.xkb)
			key := ""
			for _, dev := range d.Status().Devices {
				if dev.PerKey != nil {
					key = dev.Key
				}
			}
			res := op(t, d, "keys.layout", map[string]any{"device": key}).(map[string]any)
			if res["keyLayout"] != tc.xkb {
				t.Errorf("keyLayout %v", res["keyLayout"])
			}
			rows := res["rows"].([][]map[string]any)
			if rows[0][0]["name"] != "10:01" {
				t.Errorf("the top row is %v, not the logo", rows[0])
			}
			got := map[string]string{}
			for _, row := range rows {
				for _, c := range row {
					got[c["name"].(string)] = c["label"].(string)
				}
			}
			for name, label := range tc.want {
				if got[name] != label {
					t.Errorf("%s is labelled %q, want %q", name, got[name], label)
				}
			}
		})
	}
}

// Lighting chosen on a device's tab is that device's alone: the mouse is
// left as it was, and a later shared choice does not override it.
func TestLightingPerDevice(t *testing.T) {
	d, mouse, kbd, _ := lightBench(t)
	var kbdKey, mouseKey string
	for _, dev := range d.Status().Devices {
		if dev.PerKey != nil {
			kbdKey = dev.Key
		} else {
			mouseKey = dev.Key
		}
	}
	op(t, d, "lighting.set", map[string]any{"device": kbdKey, "source": "manual", "manual": map[string]any{"effect": "static", "color": "#00ff88"}})
	if c, _ := zone(kbd, 0); c != "00ff88" {
		t.Errorf("the keys are %s", c)
	}
	if c, _ := zone(mouse, 1); c != "" {
		t.Errorf("the mouse logo was set to %s by the keyboard's lighting", c)
	}

	op(t, d, "lighting.set", map[string]any{"source": "theme"})
	if c, _ := zone(mouse, 1); c != "ff00ff" {
		t.Errorf("the mouse logo is %s, want the shared theme colour", c)
	}
	if c, _ := zone(kbd, 0); c != "00ff88" {
		t.Errorf("the keys are %s; the shared choice overrode the keyboard's own", c)
	}

	got := op(t, d, "lighting.get", map[string]any{"device": kbdKey}).(map[string]any)
	if z := got["config"].(ZoneLighting); z.Source != "manual" || got["own"] != true {
		t.Errorf("the keyboard's lighting reads back as %+v, own %v", z, got["own"])
	}
	got = op(t, d, "lighting.get", map[string]any{"device": mouseKey}).(map[string]any)
	if z := got["config"].(ZoneLighting); z.Source != "theme" || got["own"] != false {
		t.Errorf("the mouse's lighting reads back as %+v, own %v", z, got["own"])
	}
	raw, _ := json.Marshal(map[string]any{"device": "nope", "source": "theme"})
	if _, err := d.Dispatch(context.Background(), "lighting.set", raw); err == nil {
		t.Error("lighting for a device that is not connected was accepted")
	}
}

// lighting.json from before devices had their own lighting still loads,
// as the shared choice.
func TestOldLightingFileLoads(t *testing.T) {
	var c LightingConfig
	if err := json.Unmarshal([]byte(`{"source":"theme","effect":"breathe","manual":{"effect":"","color":""}}`), &c); err != nil {
		t.Fatal(err)
	}
	if c.Source != "theme" || c.Effect != "breathe" || len(c.Devices) != 0 {
		t.Errorf("loaded %+v", c)
	}
	if z := c.zonesFor("046d:c339"); z.Source != "theme" {
		t.Errorf("a device without its own gets %+v", z)
	}
}

func keyboardKey(t *testing.T, d *Daemon) string {
	t.Helper()
	for _, dev := range d.Status().Devices {
		if dev.PerKey != nil {
			return dev.Key
		}
	}
	t.Fatal("no per-key keyboard")
	return ""
}

// A gradient spreads its colours across the keyboard, red at Esc and blue
// at Pause, and a key painted on its own keeps its colour over it.
func TestGradientPattern(t *testing.T) {
	d, _, kbd, _ := lightBench(t)
	key := keyboardKey(t, d)
	op(t, d, "keys.set", map[string]any{
		"base":    "theme",
		"pattern": map[string]any{"kind": "gradient", "colors": []string{"#ff0000", "#0000ff"}},
		"colors":  map[string]string{"1:1a": "#00ff00"},
	})
	esc, pause, w := kbd.KeyColor(0x0001, 0x29), kbd.KeyColor(0x0001, 0x48), kbd.KeyColor(0x0001, 0x1A)
	if esc[0] < 200 || esc[2] > 60 || pause[2] < 200 || pause[0] > 60 {
		t.Errorf("Esc %v, Pause %v; want red to blue", esc, pause)
	}
	if w != [3]byte{0, 0xFF, 0} {
		t.Errorf("W is %v, want its own green", w)
	}
	shown := op(t, d, "keys.layout", map[string]any{"device": key}).(map[string]any)["shown"].(map[string]string)
	if shown["1:1a"] != "#00ff00" || shown["1:29"] == shown["1:48"] {
		t.Errorf("keys.layout shows W %q, Esc %q, Pause %q", shown["1:1a"], shown["1:29"], shown["1:48"])
	}
}

// A flow is drawn frame after frame until it is taken off.
func TestFlowIsDrawnUntilCleared(t *testing.T) {
	d, _, kbd, _ := lightBench(t)
	op(t, d, "keys.set", map[string]any{
		"base":    "theme",
		"pattern": map[string]any{"kind": "flow", "colors": []string{"#ff00ff", "#00e0ff"}, "periodMs": 2000},
	})
	start := kbd.FlushCount()
	waitFor(t, "frames of the flow", func() bool { return kbd.FlushCount() > start+5 })
	op(t, d, "keys.clear", nil)
	time.Sleep(3 * flowRate)
	stopped := kbd.FlushCount()
	time.Sleep(10 * flowRate)
	if n := kbd.FlushCount(); n != stopped {
		t.Errorf("%d frames were drawn after the flow was taken off", n-stopped)
	}
}

func TestBadPatternsAreRefused(t *testing.T) {
	d, _, _, _ := lightBench(t)
	for _, p := range []map[string]any{
		{"kind": "sparkle", "colors": []string{"#ff0000", "#0000ff"}},
		{"kind": "gradient", "colors": []string{"#ff0000"}},
		{"kind": "gradient", "colors": []string{"#ff0000", "nope"}},
		{"kind": "flow", "colors": []string{"#ff0000", "#0000ff"}, "periodMs": 50},
	} {
		raw, _ := json.Marshal(map[string]any{"base": "theme", "pattern": p})
		if _, err := d.Dispatch(context.Background(), "keys.set", raw); err == nil {
			t.Errorf("pattern %v was taken", p)
		}
	}
}

// Starlight and a wave's direction reach the keyboard as they were asked.
func TestStarlightAndWaveDirection(t *testing.T) {
	d, _, kbd, _ := lightBench(t)
	key := keyboardKey(t, d)
	op(t, d, "lighting.set", map[string]any{"device": key, "source": "manual", "manual": map[string]any{"effect": "starlight", "color": "#8000ff", "color2": "#00e0ff"}})
	e := kbd.ZoneEffect(0)
	if len(e) < 7 || e[0] != 5 || hex.EncodeToString(e[1:7]) != "8000ff00e0ff" {
		t.Errorf("zone 0 got % x, want starlight at index 5 with both colours", e)
	}
	op(t, d, "lighting.set", map[string]any{"device": key, "source": "manual", "manual": map[string]any{"effect": "wave", "direction": "left", "periodMs": 6000}})
	e = kbd.ZoneEffect(0)
	if len(e) < 11 || e[0] != 4 || e[8] != 6 || e[7] != 0x70 || e[10] != 0x17 {
		t.Errorf("zone 0 got % x, want a leftward 6 s wave", e)
	}
	raw, _ := json.Marshal(map[string]any{"device": key, "source": "manual", "manual": map[string]any{"effect": "wave", "direction": "in"}})
	if _, err := d.Dispatch(context.Background(), "lighting.set", raw); err == nil {
		t.Error("a wave direction the keyboard refuses was taken")
	}
}

// The keys the game lock disables are set on the keyboard, replaced as a
// whole when they change, and set again when the keyboard comes back.
func TestGameModeKeys(t *testing.T) {
	d, _, kbd, _ := lightBench(t)
	op(t, d, "gamemode.set", map[string]any{"keys": []string{"1:14", "1:2b"}})
	if got := kbd.GameKeys(); len(got) != 2 || got[0] != 0x14 || got[1] != 0x2b {
		t.Errorf("game keys %x, want Q and Tab", got)
	}
	op(t, d, "gamemode.set", map[string]any{"keys": []string{"1:2b"}})
	if got := kbd.GameKeys(); len(got) != 1 || got[0] != 0x2b {
		t.Errorf("game keys %x, want Tab alone", got)
	}
	kbd.ForgetGameKeys()
	d.reprobeAll()
	waitFor(t, "the keys again", func() bool { return len(kbd.GameKeys()) == 1 })
	for _, bad := range []string{"10:01", "1:00", "nope"} {
		raw, _ := json.Marshal(map[string]any{"keys": []string{bad}})
		if _, err := d.Dispatch(context.Background(), "gamemode.set", raw); err == nil {
			t.Errorf("game key %q was taken", bad)
		}
	}
	if g := op(t, d, "gamemode.get", nil).(GameMode); len(g.Keys) != 1 || g.Keys[0] != "1:2b" {
		t.Errorf("gamemode.get = %+v", g)
	}
}

// Per key off keeps the layout and leaves the keys to the effect; on again
// brings the same layout back.
func TestKeysModeKeepsTheLayout(t *testing.T) {
	d, _, kbd, _ := lightBench(t)
	key := ""
	for _, dev := range d.Status().Devices {
		if dev.PerKey != nil {
			key = dev.Key
		}
	}
	op(t, d, "keys.set", map[string]any{"base": "#102030", "colors": map[string]string{"1:1a": "#ff0000"}})

	res := op(t, d, "keys.mode", map[string]any{"on": false}).(map[string]any)
	kc := res["config"].(LightingConfig).Keys
	if kc == nil || !kc.Off || kc.Colors["1:1a"] != "#ff0000" || kc.Base != "#102030" {
		t.Fatalf("after off the layout is %+v", kc)
	}
	flushes := kbd.Flushes
	op(t, d, "lighting.set", map[string]any{"device": key, "source": "manual", "manual": map[string]any{"effect": "wave"}})
	if kbd.Flushes != flushes {
		t.Error("keys were coloured one by one while per key is off")
	}
	if e := kbd.ZoneEffect(0); len(e) == 0 || e[0] != 4 {
		t.Errorf("the keys zone shows % x, want the wave", e)
	}

	op(t, d, "keys.mode", map[string]any{"on": true})
	if kbd.Flushes == flushes || kbd.KeyColor(0x0001, 0x1A) != [3]byte{0xFF, 0, 0} || kbd.KeyColor(0x0001, 0x14) != [3]byte{0x10, 0x20, 0x30} {
		t.Errorf("per key on again: W %v, Q %v", kbd.KeyColor(0x0001, 0x1A), kbd.KeyColor(0x0001, 0x14))
	}

	// On with no layout at all starts one in the theme's colour.
	op(t, d, "keys.clear", map[string]any{})
	res = op(t, d, "keys.mode", map[string]any{"on": true}).(map[string]any)
	if kc := res["config"].(LightingConfig).Keys; kc == nil || kc.Off || kc.Base != "theme" {
		t.Errorf("a fresh layout is %+v", kc)
	}
}
