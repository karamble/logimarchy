package macro

import (
	"context"
	"errors"
	"io"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/karamble/logimarchy/evdev"
	"github.com/karamble/logimarchy/xkb"
)

// testRoots holds trimmed XKB data, so the tests do not depend on the
// machine's.
var testRoots = []string{filepath.Join("..", "testdata", "xkb")}

func mustLayout(layout, variant string) *Layout {
	km, err := xkb.Load(testRoots, xkb.Names{Layout: layout, Variant: variant})
	if err != nil {
		panic(err)
	}
	return FromKeymap(km)
}

var (
	german          = mustLayout("de", "")
	germanNoDeadKey = mustLayout("de", "nodeadkeys")
	french          = mustLayout("fr", "")
)

func down(c uint16) Action { return Action{Code: c, Down: true} }
func up(c uint16) Action   { return Action{Code: c} }
func tap(c uint16) []Action {
	return []Action{down(c), up(c)}
}

const (
	kA = 30
	kC = 46
	kV = 47
	kY = 21
	kZ = 44
)

func cat(parts ...[]Action) []Action {
	var out []Action
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

func TestParse(t *testing.T) {
	for _, tc := range []struct {
		name, src string
		layout    *Layout
		want      []Action
	}{
		{"a combination", "ctrl+c", US, []Action{down(keyLeftCtrl), down(kC), up(kC), up(keyLeftCtrl)}},
		{"steps and a pause", "ctrl+c, 50ms, ctrl+v", US, cat(
			[]Action{down(keyLeftCtrl), down(kC), up(kC), up(keyLeftCtrl)},
			[]Action{{Wait: 50 * time.Millisecond}},
			[]Action{down(keyLeftCtrl), down(kV), up(kV), up(keyLeftCtrl)},
		)},
		{"seconds", "1.5s", US, []Action{{Wait: 1500 * time.Millisecond}}},
		{"named keys", "enter, f13, volume-up", US, cat(tap(keyEnter), tap(keyF13), tap(keyVolumeUp))},
		{"case does not matter", "CTRL+Shift+Z", US, []Action{down(keyLeftCtrl), down(keyLeftShift), down(kZ), up(kZ), up(keyLeftShift), up(keyLeftCtrl)}},
		{"hold and let go", "down:shift, a, up:shift", US, cat([]Action{down(keyLeftShift)}, tap(kA), []Action{up(keyLeftShift)})},
		{"text", `"aA"`, US, cat(tap(kA), []Action{down(keyLeftShift), down(kA), up(kA), up(keyLeftShift)})},
		{"a comma inside text", `"a,a"`, US, cat(tap(kA), tap(keyComma), tap(kA))},
		{"escapes", `"\"\\\n"`, US, cat(
			[]Action{down(keyLeftShift), down(keyApostrophe), up(keyApostrophe), up(keyLeftShift)},
			tap(keyBackslash), tap(keyEnter),
		)},
		{"aliases", "ctrl+plus, comma", US, cat(
			[]Action{down(keyLeftCtrl), down(keyLeftShift), down(keyEqual), up(keyEqual), up(keyLeftShift), up(keyLeftCtrl)},
			tap(keyComma),
		)},
		{"a character that needs shift", "ctrl+?", US, []Action{down(keyLeftCtrl), down(keyLeftShift), down(keySlash), up(keySlash), up(keyLeftShift), up(keyLeftCtrl)}},
		{"shift given and needed", "shift+?", US, []Action{down(keyLeftShift), down(keySlash), up(keySlash), up(keyLeftShift)}},
		{"empty steps are skipped", "a,, a,", US, cat(tap(kA), tap(kA))},
		// On a German keyboard the key labelled Z sits where US has Y.
		{"ctrl+z on de", "ctrl+z", german, []Action{down(keyLeftCtrl), down(kY), up(kY), up(keyLeftCtrl)}},
		{"y on de", `"y"`, german, tap(kZ)},
		{"altgr text on de", `"@"`, german, []Action{down(keyRightAlt), down(16), up(16), up(keyRightAlt)}},
		{"umlauts on de", `"ä"`, german, tap(keyApostrophe)},
		{"a dead key on de types with space", `"^"`, german, cat(tap(keyGrave), tap(keySpace))},
		{"no dead keys on de nodeadkeys", `"^"`, germanNoDeadKey, tap(keyGrave)},
		{"a pipe on de is on the ISO key", `"|"`, german, []Action{down(keyRightAlt), down(key102nd), up(key102nd), up(keyRightAlt)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Parse(tc.src, tc.layout)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("Parse(%q)\n got %v\nwant %v", tc.src, got, tc.want)
			}
		})
	}
}

func TestParseErrors(t *testing.T) {
	for _, tc := range []struct{ src, want string }{
		{"", "no steps"},
		{" , ", "no steps"},
		{`"open`, "not closed"},
		{"ctrl+c+v", "not a modifier"},
		{"hyper+a", "not a modifier"},
		{"ctrl+nokey", "not a key"},
		{"ctrl+", "not a key"},
		{"0ms", "from 1ms"},
		{"31s", "from 1ms"},
		{"30s, 30s, 1s", "in all"},
		{`"ä"`, "cannot be typed on the us"},
		{"ctrl+ü", "not on the us"},
		{`"a\q"`, "not an escape"},
		{`"a" b`, "nothing after"},
		{strings.Repeat("a,", MaxSource), "bytes long"},
		{`"` + strings.Repeat("A", 2500) + `"`, "presses"},
	} {
		_, err := Parse(tc.src, US)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("Parse(%.30q) = %v, want an error mentioning %q", tc.src, err, tc.want)
		}
	}
}

// Read from the system's XKB data, a layout types each character the
// plainest way it can.
func TestFromKeymap(t *testing.T) {
	for _, tc := range []struct {
		name, src string
		layout    *Layout
		want      []Action
	}{
		// AZERTY: the digits need Shift.
		{"a digit on fr", `"1"`, french, []Action{down(keyLeftShift), down(2), up(2), up(keyLeftShift)}},
		{"a on fr", `"a"`, french, tap(16)},
		// On de the apostrophe has a key of its own, so the dead acute is
		// not used for it.
		{"an apostrophe on de", `"'"`, german, []Action{down(keyLeftShift), down(keyBackslash), up(keyBackslash), up(keyLeftShift)}},
		// de puts a plain tilde on AltGr+plus, over latin's dead one.
		{"a tilde on de", `"~"`, german, []Action{down(keyRightAlt), down(keyRightBrace), up(keyRightBrace), up(keyRightAlt)}},
		{"a capital sharp s on de", `"ẞ"`, german, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Parse(tc.src, tc.layout)
			if tc.want == nil {
				if err == nil {
					t.Errorf("Parse(%q) typed %v; only the fifth level has it", tc.src, got)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("Parse(%q)\n got %v\nwant %v", tc.src, got, tc.want)
			}
		})
	}
	if german.Name != "de" || germanNoDeadKey.Name != "de(nodeadkeys)" {
		t.Errorf("names %q %q", german.Name, germanNoDeadKey.Name)
	}
}

func TestTriggerCode(t *testing.T) {
	if c, ok := TriggerCode("f13"); !ok || c != 183 {
		t.Errorf("f13 = %d %v", c, ok)
	}
	if c, ok := TriggerCode("f24"); !ok || c != 194 {
		t.Errorf("f24 = %d %v", c, ok)
	}
	for _, bad := range []string{"f12", "f25", "a", ""} {
		if _, ok := TriggerCode(bad); ok {
			t.Errorf("%q is not a trigger", bad)
		}
	}
}

// fakeSource is a mouse's keyboard interface fed from a test.
type fakeSource struct {
	ch     chan []evdev.Event
	closed chan struct{}
	once   sync.Once
}

func newSource() *fakeSource {
	return &fakeSource{ch: make(chan []evdev.Event, 8), closed: make(chan struct{})}
}

func (s *fakeSource) Read() ([]evdev.Event, error) {
	select {
	case evs := <-s.ch:
		return evs, nil
	case <-s.closed:
		return nil, io.EOF
	}
}

func (s *fakeSource) Close() error {
	s.once.Do(func() { close(s.closed) })
	return nil
}

func (s *fakeSource) press(code uint16) {
	s.ch <- []evdev.Event{{Type: evdev.EvKey, Code: code, Value: 1}, {Type: evdev.EvSyn}}
	s.ch <- []evdev.Event{{Type: evdev.EvKey, Code: code, Value: 0}, {Type: evdev.EvSyn}}
}

// fakeKeyboard records what a macro typed.
type fakeKeyboard struct {
	mu      sync.Mutex
	keys    []Action
	closed  bool
	failAt  int // the call, counted from 1, that fails, once
	calls   int
	created int
}

func (k *fakeKeyboard) Key(code uint16, d bool) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.closed {
		return errors.New("closed")
	}
	k.calls++
	if k.calls == k.failAt {
		return errors.New("the keyboard went away")
	}
	k.keys = append(k.keys, Action{Code: code, Down: d})
	return nil
}

func (k *fakeKeyboard) Close() error {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.closed = true
	return nil
}

func (k *fakeKeyboard) typed() []Action {
	k.mu.Lock()
	defer k.mu.Unlock()
	return append([]Action(nil), k.keys...)
}

type bench struct {
	e      *Engine
	src    *fakeSource
	kb     *fakeKeyboard
	events chan report
	opened chan string
}

func newBench(t *testing.T, layout string) *bench {
	t.Helper()
	b := &bench{src: newSource(), kb: &fakeKeyboard{}, events: make(chan report, 16), opened: make(chan string, 4)}
	hw := Hardware{
		Find: func() ([]evdev.Node, error) {
			return []evdev.Node{{Path: "/dev/input/event21", Name: "Logitech G502 HERO Gaming Mouse Keyboard", USBID: "046d:c08b"}}, nil
		},
		Open: func(path string) (Source, error) {
			b.opened <- path
			return b.src, nil
		},
		Keyboard: func() (Keyboard, error) {
			b.kb.mu.Lock()
			b.kb.created++
			b.kb.closed = false
			b.kb.mu.Unlock()
			return b.kb, nil
		},
		Layout: func(context.Context) (xkb.Names, error) { return xkb.Names{Layout: layout}, nil },
		Keymap: func(n xkb.Names) (*xkb.Keymap, error) { return xkb.Load(testRoots, n) },
	}
	b.e = New(hw, nil, func(name string, data any) {
		if r, ok := data.(report); ok && name == "macro" {
			b.events <- r
		}
	})
	b.e.Gap, b.e.Settle = 0, 0
	t.Cleanup(b.e.Close)
	return b
}

func (b *bench) wait(t *testing.T, state string) report {
	t.Helper()
	for {
		select {
		case r := <-b.events:
			if r.State == state {
				return r
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("no %q event", state)
		}
	}
}

func TestEnginePlaysOnTrigger(t *testing.T) {
	b := newBench(t, "de")
	b.e.Set(Config{Macros: []Macro{
		{ID: "m1", Name: "undo", Trigger: "f13", Steps: "ctrl+z"},
		{ID: "m2", Name: "hello", Trigger: "f14", Steps: `"hi"`},
	}})
	<-b.opened
	b.src.press(keyF13)
	if r := b.wait(t, StateDone); r.ID != "m1" {
		t.Errorf("played %q, want m1", r.ID)
	}
	want := []Action{down(keyLeftCtrl), down(kY), up(kY), up(keyLeftCtrl)}
	if got := b.kb.typed(); !reflect.DeepEqual(got, want) {
		t.Errorf("typed %v, want %v", got, want)
	}
}

// Only a press starts a macro: a release, a key held down repeating, or a
// key that is not a trigger does nothing.
func TestEngineIgnoresOtherEvents(t *testing.T) {
	b := newBench(t, "us")
	b.e.Set(Config{Macros: []Macro{{ID: "m1", Name: "a", Trigger: "f13", Steps: "a"}}})
	<-b.opened
	b.src.ch <- []evdev.Event{{Type: evdev.EvKey, Code: keyF13, Value: 2}, {Type: evdev.EvKey, Code: keyF13, Value: 0}}
	b.src.ch <- []evdev.Event{{Type: evdev.EvKey, Code: kA, Value: 1}, {Type: evdev.EvKey, Code: keyF13 + 1, Value: 1}}
	b.src.ch <- []evdev.Event{{Type: 4, Code: keyF13, Value: 1}} // EV_MSC
	b.src.press(keyF13)
	b.wait(t, StateDone)
	if got := b.kb.typed(); len(got) != 2 {
		t.Errorf("typed %v, want one tap of a", got)
	}
}

func TestEngineListensOnlyWhenArmed(t *testing.T) {
	b := newBench(t, "us")
	b.e.Set(Config{Macros: []Macro{{ID: "m1", Name: "on request", Steps: "a"}}})
	select {
	case p := <-b.opened:
		t.Fatalf("opened %s with no macro on a trigger", p)
	case <-time.After(50 * time.Millisecond):
	}
	if s := b.e.State(); len(s.Listening) != 0 {
		t.Errorf("listening on %v", s.Listening)
	}
	// A macro without a trigger still plays on request.
	if err := b.e.Play("on request"); err != nil {
		t.Fatal(err)
	}
	b.wait(t, StateDone)
	// With no macros at all the virtual keyboard goes too.
	b.e.Set(Config{})
	if !b.kb.closed {
		t.Error("the virtual keyboard outlived the last macro")
	}
}

// A macro that fails half way, or is cut off by Close, lets go of every
// key it pressed.
func TestEngineReleasesHeldKeys(t *testing.T) {
	b := newBench(t, "us")
	b.kb.failAt = 4 // the release of a
	b.e.Set(Config{Macros: []Macro{{ID: "m1", Name: "hold", Steps: "down:shift, down:ctrl, a, b"}}})
	if err := b.e.Play("m1"); err != nil {
		t.Fatal(err)
	}
	b.wait(t, StateFailed)
	// The engine lets go of what it pressed, a, ctrl and shift, in reverse,
	// before it reports the failure. The fake refused only the one call.
	got := b.kb.typed()
	want := []Action{down(keyLeftShift), down(keyLeftCtrl), down(kA), up(kA), up(keyLeftCtrl), up(keyLeftShift)}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("typed %v, want %v", got, want)
	}
}

func TestEngineCloseStopsAPause(t *testing.T) {
	b := newBench(t, "us")
	b.e.Set(Config{Macros: []Macro{{ID: "m1", Name: "slow", Steps: "down:shift, 20s, a"}}})
	if err := b.e.Play("m1"); err != nil {
		t.Fatal(err)
	}
	b.wait(t, StatePlaying)
	done := make(chan struct{})
	go func() { b.e.Close(); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Close waited out the pause")
	}
	want := []Action{down(keyLeftShift), up(keyLeftShift)}
	if got := b.kb.typed(); !reflect.DeepEqual(got, want) {
		t.Errorf("typed %v, want %v", got, want)
	}
}

func TestEngineOneAtATime(t *testing.T) {
	b := newBench(t, "us")
	b.e.Set(Config{Macros: []Macro{{ID: "m1", Name: "slow", Steps: "a, 300ms, a"}, {ID: "m2", Name: "b", Steps: "b"}}})
	if err := b.e.Play("m1"); err != nil {
		t.Fatal(err)
	}
	b.wait(t, StatePlaying)
	if err := b.e.Play("m2"); !errors.Is(err, ErrBusy) {
		t.Errorf("a second macro while one plays = %v, want ErrBusy", err)
	}
	b.wait(t, StateDone)
	if err := b.e.Play("nope"); err == nil {
		t.Error("playing a macro that does not exist should fail")
	}
}

func TestCheck(t *testing.T) {
	b := newBench(t, "us")
	got := b.e.Check(Config{Macros: []Macro{
		{ID: "1", Name: "ok", Trigger: "f13", Steps: "a"},
		{ID: "2", Name: "same key", Trigger: "f13", Steps: "a"},
		{ID: "3", Name: "bad key", Trigger: "f12", Steps: "a"},
		{ID: "4", Name: "bad steps", Steps: "ctrl+nokey"},
	}})
	if len(got) != 3 || got[0].ID != "2" || got[1].ID != "3" || got[2].ID != "4" {
		t.Errorf("Check = %+v", got)
	}
}

func TestStateNotesAnUnknownLayout(t *testing.T) {
	b := newBench(t, "xx")
	s := b.e.State()
	if s.Layout != "us" || !strings.Contains(s.Note, "xx") {
		t.Errorf("State layout %q note %q", s.Layout, s.Note)
	}
	if len(s.Triggers) != 12 || s.Triggers[0] != "f13" {
		t.Errorf("Triggers = %v", s.Triggers)
	}
}

// A key's HID usage leads to the character it types on a layout, which is
// how a keyboard is drawn with its own labels.
func TestUsageToCharacter(t *testing.T) {
	for _, tc := range []struct {
		l     *Layout
		usage byte
		want  rune
	}{
		{US, 0x1D, 'z'}, {german, 0x1D, 'y'}, {german, 0x1C, 'z'},
		{german, 0x2F, 'ü'}, {german, 0x33, 'ö'}, {german, 0x34, 'ä'}, {german, 0x2D, 'ß'},
		{german, 0x35, '^'}, {german, 0x32, '#'}, {german, 0x64, '<'}, {german, 0x38, '-'},
		{US, 0x35, '`'}, {US, 0x1E, '1'}, {US, 0x27, '0'},
	} {
		code, ok := UsageCode(tc.usage)
		if !ok {
			t.Errorf("usage %#x has no key code", tc.usage)
			continue
		}
		if got, ok := tc.l.Char(code); !ok || got != tc.want {
			t.Errorf("%s usage %#x = %q, want %q", tc.l.Name, tc.usage, got, tc.want)
		}
	}
	if _, ok := UsageCode(0x28); ok {
		t.Error("Enter types no character and has no entry")
	}
	if US.AltGr || !german.AltGr {
		t.Error("only the German layout has AltGr")
	}
}

// One key plays the macro for the focused app when there is one, and the
// macro for every other app otherwise.
func TestMacrosPerApp(t *testing.T) {
	b := newBench(t, "us")
	focused := "firefox"
	b.e.SetFocus(func() string { return focused })
	b.e.Set(Config{Macros: []Macro{
		{ID: "g", Name: "general", Trigger: "f13", Steps: "a"},
		{ID: "s", Name: "steam", Trigger: "f13", Steps: "b", Apps: []string{"steam_app_*"}},
	}})
	<-b.opened
	b.src.press(keyF13)
	if r := b.wait(t, StateDone); r.ID != "g" {
		t.Errorf("in firefox %q played, want the general one", r.ID)
	}
	focused = "steam_app_730"
	b.src.press(keyF13)
	if r := b.wait(t, StateDone); r.ID != "s" {
		t.Errorf("in a game %q played, want the game's", r.ID)
	}
}

func TestMatchClass(t *testing.T) {
	for _, tc := range []struct {
		pattern, class string
		want           bool
	}{
		{"firefox", "firefox", true}, {"Firefox", "firefox", true}, {"firefox", "firefox-esr", false},
		{"steam_app_*", "steam_app_730", true}, {"steam_app_*", "steam", false},
		{"*term*", "xterm-256", true}, {"*.ghostty", "com.mitchellh.ghostty", true}, {"a*c", "abd", false},
	} {
		if got := matchClass(tc.pattern, tc.class); got != tc.want {
			t.Errorf("matchClass(%q, %q) = %v", tc.pattern, tc.class, got)
		}
	}
}

func TestOneMacroPerKeyAndApps(t *testing.T) {
	b := newBench(t, "us")
	got := b.e.Check(Config{Macros: []Macro{
		{ID: "1", Name: "a", Trigger: "f13", Steps: "a"},
		{ID: "2", Name: "b", Trigger: "f13", Steps: "a", Apps: []string{"firefox"}},
		{ID: "3", Name: "c", Trigger: "f13", Steps: "a", Apps: []string{"firefox"}},
		{ID: "4", Name: "d", Trigger: "f13", Steps: "a"},
	}})
	if len(got) != 2 || got[0].ID != "3" || got[1].ID != "4" {
		t.Errorf("Check = %+v, want the second firefox and the second general macro refused", got)
	}
}
