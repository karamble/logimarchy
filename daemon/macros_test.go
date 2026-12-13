package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/karamble/logimarchy/evdev"
	"github.com/karamble/logimarchy/macro"
	"github.com/karamble/logimarchy/proto"
	"github.com/karamble/logimarchy/store"
	"github.com/karamble/logimarchy/xkb"
)

// keyLog is a virtual keyboard that writes down what it is asked to type.
type keyLog struct {
	mu   sync.Mutex
	keys []string
}

func (k *keyLog) Key(code uint16, down bool) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	dir := "up"
	if down {
		dir = "down"
	}
	k.keys = append(k.keys, dir+" "+strconv.Itoa(int(code)))
	return nil
}

func (k *keyLog) Close() error { return nil }

func (k *keyLog) typed() []string {
	k.mu.Lock()
	defer k.mu.Unlock()
	return append([]string(nil), k.keys...)
}

// mouseKeys is the mouse's keyboard interface, fed from a test.
type mouseKeys struct {
	ch     chan []evdev.Event
	closed chan struct{}
	once   sync.Once
}

func (m *mouseKeys) Read() ([]evdev.Event, error) {
	select {
	case evs := <-m.ch:
		return evs, nil
	case <-m.closed:
		return nil, io.EOF
	}
}

func (m *mouseKeys) Close() error {
	m.once.Do(func() { close(m.closed) })
	return nil
}

type macroBench struct {
	d      *Daemon
	dir    string
	kb     *keyLog
	src    *mouseKeys
	opened chan struct{}
}

func newMacroBench(t *testing.T, dirPath string) *macroBench {
	t.Helper()
	mb := &macroBench{dir: dirPath, kb: &keyLog{}, src: &mouseKeys{ch: make(chan []evdev.Event, 4), closed: make(chan struct{})}, opened: make(chan struct{}, 4)}
	dir, err := store.Open(dirPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { dir.Close() })
	b := newBench()
	hw := macro.Hardware{
		Find: func() ([]evdev.Node, error) {
			return []evdev.Node{{Path: "/dev/input/event21", Name: "Logitech G502 HERO Gaming Mouse Keyboard", USBID: "046d:c08b"}}, nil
		},
		Open: func(string) (macro.Source, error) {
			mb.opened <- struct{}{}
			return mb.src, nil
		},
		Keyboard: func() (macro.Keyboard, error) { return mb.kb, nil },
		Layout:   func(context.Context) (xkb.Names, error) { return xkb.Names{Layout: "de"}, nil },
		Keymap:   testKeymaps,
	}
	mb.d = New(Options{Version: "test", Scan: b.scan, Open: b.open, PollEvery: time.Hour, Store: dir, ThemeDir: t.TempDir(), Macros: hw})
	mb.d.macros.Gap, mb.d.macros.Settle = 0, 0
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { mb.d.Run(ctx, nil, nil); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	return mb
}

func macroState(t *testing.T, res any) macro.State {
	t.Helper()
	s, ok := res.(macro.State)
	if !ok {
		t.Fatalf("the reply is a %T, not the macro state", res)
	}
	return s
}

func TestMacrosAreKept(t *testing.T) {
	path := filepath.Join(t.TempDir(), "logimarchy")
	mb := newMacroBench(t, path)
	s := macroState(t, op(t, mb.d, "macros.set", map[string]any{
		"macros": []map[string]any{
			{"name": "  undo  ", "trigger": "F13", "steps": "ctrl+z"},
			{"steps": `"hello"`},
		},
	}))
	if len(s.Config.Macros) != 2 {
		t.Fatalf("kept %d macros", len(s.Config.Macros))
	}
	m0, m1 := s.Config.Macros[0], s.Config.Macros[1]
	if m0.Name != "undo" || m0.Trigger != "f13" || m0.ID == "" {
		t.Errorf("the first macro came back as %+v", m0)
	}
	if m1.Name != "Macro 2" || m1.ID == "" || m1.ID == m0.ID {
		t.Errorf("the second macro came back as %+v", m1)
	}
	if s.Layout != "de" || s.Config.Layout != "auto" {
		t.Errorf("layout %q, configured %q", s.Layout, s.Config.Layout)
	}

	info, err := os.Stat(filepath.Join(path, macrosFile))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("%s is mode %04o", macrosFile, info.Mode().Perm())
	}

	// A daemon started later finds them.
	again := newMacroBench(t, path)
	waitFor(t, "the macros to load", func() bool {
		return len(macroState(t, op(t, again.d, "macros.get", nil)).Config.Macros) == 2
	})
}

func TestBadMacrosAreRefused(t *testing.T) {
	mb := newMacroBench(t, filepath.Join(t.TempDir(), "logimarchy"))
	for _, tc := range []struct {
		name string
		cfg  map[string]any
		want string
	}{
		{"a key that does not exist", map[string]any{"macros": []map[string]any{{"name": "x", "steps": "ctrl+nokey"}}}, "not a key"},
		{"a trigger twice", map[string]any{"macros": []map[string]any{{"trigger": "f13", "steps": "a"}, {"trigger": "f13", "steps": "b"}}}, "already starts"},
		{"a trigger a keyboard has", map[string]any{"macros": []map[string]any{{"trigger": "f5", "steps": "a"}}}, "not a trigger"},
		{"a layout the system does not have", map[string]any{"layout": "xx", "macros": []map[string]any{}}, "cannot be used"},
		{"a layout name that is not one", map[string]any{"layout": "../de", "macros": []map[string]any{}}, "cannot be used"},
		{"a name with a control character", map[string]any{"macros": []map[string]any{{"name": "a\nb", "steps": "a"}}}, "plain text"},
	} {
		raw, _ := json.Marshal(tc.cfg)
		_, err := mb.d.Dispatch(context.Background(), "macros.set", raw)
		perr, ok := errors.AsType[*proto.Error](err)
		if !ok || perr.Kind != proto.KindInvalid || !strings.Contains(perr.Message, tc.want) {
			t.Errorf("%s: got %v, want an invalid error mentioning %q", tc.name, err, tc.want)
		}
	}
	if _, err := os.Stat(filepath.Join(mb.dir, macrosFile)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a refused set wrote %s: %v", macrosFile, err)
	}
}

// A press of the trigger on the mouse types the macro, through the German
// layout the desktop reports.
func TestMacroPlaysOnTheMouseButton(t *testing.T) {
	mb := newMacroBench(t, filepath.Join(t.TempDir(), "logimarchy"))
	op(t, mb.d, "macros.set", map[string]any{"macros": []map[string]any{{"name": "undo", "trigger": "f13", "steps": "ctrl+z"}}})
	select {
	case <-mb.opened:
	case <-time.After(2 * time.Second):
		t.Fatal("the mouse's keys were never opened")
	}
	mb.src.ch <- []evdev.Event{{Type: evdev.EvKey, Code: evdev.KeyF13, Value: 1}, {Type: evdev.EvSyn}}
	// ctrl, then the key labelled Z on a German keyboard, KEY_Y.
	want := []string{"down 29", "down 21", "up 21", "up 29"}
	waitFor(t, "the macro to type", func() bool { return len(mb.kb.typed()) == len(want) })
	if got := mb.kb.typed(); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("typed %v, want %v", got, want)
	}
	s := macroState(t, op(t, mb.d, "macros.get", nil))
	if len(s.Listening) != 1 || s.Listening[0].Path != "/dev/input/event21" {
		t.Errorf("listening on %+v", s.Listening)
	}
}

func TestPlayOnRequest(t *testing.T) {
	mb := newMacroBench(t, filepath.Join(t.TempDir(), "logimarchy"))
	op(t, mb.d, "macros.set", map[string]any{"macros": []map[string]any{{"name": "hi", "steps": `"hi"`}}})
	op(t, mb.d, "macros.play", map[string]any{"macro": "hi"})
	waitFor(t, "the macro to type", func() bool { return len(mb.kb.typed()) == 4 })
	for _, bad := range []map[string]any{{"macro": "nope"}, {"macro": "hi", "delayMs": -1}, {"macro": "hi", "delayMs": 60000}} {
		raw, _ := json.Marshal(bad)
		if _, err := mb.d.Dispatch(context.Background(), "macros.play", raw); err == nil {
			t.Errorf("macros.play %v should fail", bad)
		}
	}
}

// A delayed play answers at once and types once the delay is over.
func TestPlayAfterADelay(t *testing.T) {
	mb := newMacroBench(t, filepath.Join(t.TempDir(), "logimarchy"))
	op(t, mb.d, "macros.set", map[string]any{"macros": []map[string]any{{"name": "hi", "steps": `"hi"`}}})
	start := time.Now()
	op(t, mb.d, "macros.play", map[string]any{"macro": "hi", "delayMs": 150})
	if n := len(mb.kb.typed()); n != 0 {
		t.Fatalf("typed %d keys before the delay was over", n)
	}
	waitFor(t, "the macro to type", func() bool { return len(mb.kb.typed()) == 4 })
	if since := time.Since(start); since < 150*time.Millisecond {
		t.Errorf("typed after %v, before the delay was over", since)
	}
}
