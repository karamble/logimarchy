package daemon

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/karamble/logimarchy/apps"
	"github.com/karamble/logimarchy/fakedev"
	"github.com/karamble/logimarchy/store"
)

// focusFeed stands in for Hyprland: the test says which window has the
// focus, and can see whether anything is watching.
type focusFeed struct {
	mu      sync.Mutex
	ch      chan apps.Window
	started int
	ctx     context.Context
}

func (f *focusFeed) watch(ctx context.Context) <-chan apps.Window {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.started++
	f.ctx = ctx
	f.ch = make(chan apps.Window, 4)
	return f.ch
}

func (f *focusFeed) watching() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.ctx != nil && f.ctx.Err() == nil
}

func (f *focusFeed) focus(class, title string) {
	f.mu.Lock()
	ch := f.ch
	f.mu.Unlock()
	ch <- apps.Window{Class: class, Title: title}
}

type appBench struct {
	d     *Daemon
	mouse *fakedev.Device
	feed  *focusFeed
	dir   string
}

func newAppBench(t *testing.T) *appBench {
	t.Helper()
	ab := &appBench{feed: &focusFeed{}, dir: filepath.Join(t.TempDir(), "logimarchy")}
	theme := t.TempDir()
	os.WriteFile(filepath.Join(theme, "keyboard.rgb"), []byte("ff00ff\n"), 0o644)
	b := newBench()
	ab.mouse = fakedev.G502HeroAsFound()
	b.plug("/dev/hidraw6", ab.mouse)
	dir, err := store.Open(ab.dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { dir.Close() })
	ab.d = New(Options{
		Version: "test", Scan: b.scan, Open: b.open, PollEvery: time.Hour, Store: dir, ThemeDir: theme,
		Focus: ab.feed.watch,
		Windows: func(context.Context) ([]apps.Window, error) {
			return []apps.Window{{Class: "firefox", Title: "news"}, {Class: "steam_app_730", Title: "game"}}, nil
		},
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { ab.d.Run(ctx, nil, nil); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	waitFor(t, "the mouse", probed(ab.d, 1))
	// Profile 1 alone and active, then profile 2 on for the game.
	key := mouseState(ab.d).Key
	if _, err := editOp(ab.d, key, map[string]any{"profile": 1, "only": true, "activate": true}); err != nil {
		t.Fatal(err)
	}
	if _, err := editOp(ab.d, key, map[string]any{"profile": 2, "enabled": true}); err != nil {
		t.Fatal(err)
	}
	op(t, ab.d, "lighting.set", map[string]any{"source": "theme"})
	return ab
}

func (ab *appBench) profile() byte {
	p, _ := ab.mouse.State()
	return p
}

// Nothing watches the focus until per-app profiles are switched on, and
// switching them off stops it.
func TestFocusIsOnlyWatchedWhenOn(t *testing.T) {
	ab := newAppBench(t)
	time.Sleep(50 * time.Millisecond)
	if ab.feed.started != 0 {
		t.Fatal("the focus was watched with per-app profiles off")
	}
	st := op(t, ab.d, "apps.get", nil).(map[string]any)
	if st["enabled"] != false || len(st["windows"].([]apps.Window)) != 0 {
		t.Errorf("with per-app profiles off, apps.get listed %v", st["windows"])
	}
	op(t, ab.d, "settings.set", map[string]any{"perApp": true})
	waitFor(t, "the watcher", ab.feed.watching)
	st = op(t, ab.d, "apps.get", nil).(map[string]any)
	if len(st["windows"].([]apps.Window)) != 2 {
		t.Errorf("with per-app profiles on, apps.get listed %v", st["windows"])
	}
	op(t, ab.d, "settings.set", map[string]any{"perApp": false})
	waitFor(t, "the watcher to stop", func() bool { return !ab.feed.watching() })

	b, err := os.ReadFile(filepath.Join(ab.dir, settingsFile))
	if err != nil || !strings.Contains(string(b), `"perApp": false`) {
		t.Errorf("settings.json: %s %v", b, err)
	}
}

// Focusing a game switches the mouse to its profile and the lights to its
// colour; focusing anything else puts both back.
func TestRulesFollowTheFocus(t *testing.T) {
	ab := newAppBench(t)
	op(t, ab.d, "settings.set", map[string]any{"perApp": true})
	op(t, ab.d, "apps.set", map[string]any{"rules": []map[string]any{
		{"class": "steam_app_*", "profile": 2, "light": map[string]any{"effect": "static", "color": "#ff0000"}},
	}})
	waitFor(t, "the watcher", ab.feed.watching)

	ab.feed.focus("steam_app_730", "Counter-Strike")
	waitFor(t, "profile 2", func() bool { return ab.profile() == 2 })
	waitFor(t, "the game's colour", func() bool { c, _ := zone(ab.mouse, 1); return c == "ff0000" })

	ab.feed.focus("firefox", "news")
	waitFor(t, "profile 1 again", func() bool { return ab.profile() == 1 })
	waitFor(t, "the theme colour again", func() bool { c, _ := zone(ab.mouse, 1); return c == "ff00ff" })

	// Off while the game has the focus: the mouse goes back as well.
	ab.feed.focus("steam_app_730", "Counter-Strike")
	waitFor(t, "profile 2", func() bool { return ab.profile() == 2 })
	op(t, ab.d, "settings.set", map[string]any{"perApp": false})
	waitFor(t, "profile 1 after switching off", func() bool { return ab.profile() == 1 })
}

// A window that keeps the focus only for a moment does not switch the
// mouse.
func TestPassingFocusDoesNotSwitch(t *testing.T) {
	ab := newAppBench(t)
	op(t, ab.d, "settings.set", map[string]any{"perApp": true})
	op(t, ab.d, "apps.set", map[string]any{"rules": []map[string]any{{"class": "steam_app_*", "profile": 2}}})
	waitFor(t, "the watcher", ab.feed.watching)
	ab.feed.focus("steam_app_730", "")
	ab.feed.focus("firefox", "")
	time.Sleep(3 * focusSettle)
	if p := ab.profile(); p != 1 {
		t.Errorf("a window passed through switched the mouse to profile %d", p)
	}
}

func TestAppRulesAreChecked(t *testing.T) {
	ab := newAppBench(t)
	for _, tc := range []struct {
		cfg  map[string]any
		want string
	}{
		{map[string]any{"rules": []map[string]any{{"class": "x", "profile": 3}}}, "profile 3 is off"},
		{map[string]any{"default": 4, "rules": []map[string]any{}}, "profile 4 is off"},
		{map[string]any{"rules": []map[string]any{{"class": "x", "profile": 9}}}, "no profile 9"},
		{map[string]any{"rules": []map[string]any{{"profile": 1}}}, "window class"},
	} {
		raw, _ := json.Marshal(tc.cfg)
		_, err := ab.d.Dispatch(context.Background(), "apps.set", raw)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("apps.set %v = %v, want an error mentioning %q", tc.cfg, err, tc.want)
		}
	}
	st := op(t, ab.d, "apps.set", map[string]any{"default": 1, "rules": []map[string]any{{"class": " firefox ", "profile": 2}}}).(map[string]any)
	rules := st["config"].(apps.Config).Rules
	if len(rules) != 1 || rules[0].Class != "firefox" || rules[0].ID == "" {
		t.Errorf("kept %+v", rules)
	}
	if _, err := os.Stat(filepath.Join(ab.dir, appsFile)); err != nil {
		t.Error(err)
	}
	if _, err := ab.d.Dispatch(context.Background(), "settings.set", json.RawMessage(`{"bar":"rainbow"}`)); err == nil {
		t.Error("a bar setting that does not exist was taken")
	}
}

// While the panel is open the rules rest: the mouse goes back to the
// profile from before the rule and the lights to the chosen colour, a
// focus change is only noted, and closing the panel applies the rule for
// the window that has the focus then.
func TestRulesRestWhileThePanelIsOpen(t *testing.T) {
	ab := newAppBench(t)
	op(t, ab.d, "settings.set", map[string]any{"perApp": true})
	op(t, ab.d, "apps.set", map[string]any{"rules": []map[string]any{
		{"class": "steam_app_*", "profile": 2, "light": map[string]any{"effect": "static", "color": "#ff0000"}},
	}})
	waitFor(t, "the watcher", ab.feed.watching)
	ab.feed.focus("steam_app_730", "game")
	waitFor(t, "the game's profile", func() bool { return ab.profile() == 2 })

	op(t, ab.d, "apps.rest", map[string]any{"on": true})
	if p := ab.profile(); p != 1 {
		t.Errorf("with the panel open the mouse is on profile %d, want 1", p)
	}
	if c, _ := zone(ab.mouse, 1); c != "ff00ff" {
		t.Errorf("with the panel open the logo is %s, want the theme colour", c)
	}
	ab.feed.focus("steam_app_570", "another game")
	time.Sleep(3 * focusSettle)
	if p := ab.profile(); p != 1 {
		t.Errorf("a focus change while resting switched the mouse to %d", p)
	}

	op(t, ab.d, "apps.rest", map[string]any{"on": false})
	waitFor(t, "the rule again", func() bool { return ab.profile() == 2 })
	if c, _ := zone(ab.mouse, 1); c != "ff0000" {
		t.Errorf("after the panel closed the logo is %s, want the rule's red", c)
	}
}
