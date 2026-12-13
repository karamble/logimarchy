package macro

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/karamble/logimarchy/evdev"
	"github.com/karamble/logimarchy/xkb"
)

// Macro is one macro as the settings keep it.
type Macro struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Trigger is the key that starts the macro, f13 to f24, or "" for a
	// macro that is only played on request.
	Trigger string `json:"trigger"`
	Steps   string `json:"steps"`
	// Apps, when set, are the window classes the macro plays in, with *
	// for any run of characters. A trigger plays the macro for the focused
	// app if it has one, and the macro without apps otherwise.
	Apps []string `json:"apps,omitempty"`
}

// Config is every macro and the layout their text is typed for.
type Config struct {
	// Layout is "auto" or "" to follow the desktop, or an XKB layout such
	// as "fr" or "de(nodeadkeys)".
	Layout string  `json:"layout,omitempty"`
	Macros []Macro `json:"macros"`
}

// Source is a stream of input events, such as an evdev.Reader.
type Source interface {
	Read() ([]evdev.Event, error)
	Close() error
}

// Keyboard types keys, such as an evdev.Keyboard.
type Keyboard interface {
	Key(code uint16, down bool) error
	Close() error
}

// Hardware is what the engine reaches the machine through. Tests replace
// every field.
type Hardware struct {
	// Find lists the input nodes triggers arrive on.
	Find func() ([]evdev.Node, error)
	Open func(path string) (Source, error)
	// Keyboard creates the virtual keyboard macros type on.
	Keyboard func() (Keyboard, error)
	// Layout reports the desktop's XKB layout, variant and options.
	Layout func(context.Context) (xkb.Names, error)
	// Keymap reads a layout. Left nil, it is read from the system's XKB
	// data.
	Keymap func(xkb.Names) (*xkb.Keymap, error)
}

// Real is the machine's hardware: the mouse keyboard interfaces sysfs
// lists, a virtual keyboard on /dev/uinput, the layout the desktop reports,
// and the system's XKB data.
func Real(layout func(context.Context) (xkb.Names, error)) Hardware {
	return Hardware{
		Find: func() ([]evdev.Node, error) { return evdev.MouseKeys(evdev.SysfsClass) },
		Open: func(path string) (Source, error) { return evdev.Open(path) },
		Keyboard: func() (Keyboard, error) {
			return evdev.NewKeyboard(evdev.UinputPath, "Logimarchy macro keyboard")
		},
		Layout: layout,
		Keymap: func(n xkb.Names) (*xkb.Keymap, error) { return xkb.Load(xkb.Roots(), n) },
	}
}

// Event states a macro reports.
const (
	StatePlaying = "playing"
	StateDone    = "done"
	StateFailed  = "failed"
)

// Engine listens for triggers and plays macros, one at a time.
type Engine struct {
	hw     Hardware
	log    *slog.Logger
	notify func(name string, data any)

	// Gap is the pause after every key event, so an application that polls
	// sees each one. Settle is how long a fresh virtual keyboard is left
	// before it types, while the desktop takes it in.
	Gap    time.Duration
	Settle time.Duration

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	mu        sync.Mutex
	cfg       Config
	listeners map[string]*listener
	kb        Keyboard
	kbErr     error
	playing   string
	focus     func() string
	desktop   xkb.Names
	desktopOK bool
	desktopAt time.Time
	keymaps   map[xkb.Names]keymapResult
	inputErr  string
}

type keymapResult struct {
	layout *Layout
	err    error
}

type listener struct {
	node evdev.Node
	src  Source
}

// New returns an engine with no macros. notify, if not nil, receives a
// "macro" event whenever one starts, ends or fails.
func New(hw Hardware, log *slog.Logger, notify func(string, any)) *Engine {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	if notify == nil {
		notify = func(string, any) {}
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &Engine{
		hw: hw, log: log, notify: notify,
		Gap: 6 * time.Millisecond, Settle: 400 * time.Millisecond,
		ctx: ctx, cancel: cancel,
		listeners: map[string]*listener{},
		keymaps:   map[xkb.Names]keymapResult{},
	}
}

// Problem is a macro that does not compile.
type Problem struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Error string `json:"error"`
}

// Check compiles every macro against the current layout and checks the
// triggers, without changing anything.
func (e *Engine) Check(cfg Config) []Problem {
	l, _ := e.layoutFor(cfg.Layout)
	var out []Problem
	seen := map[string]string{}
	for _, m := range cfg.Macros {
		fail := func(err string) { out = append(out, Problem{ID: m.ID, Name: m.Name, Error: err}) }
		if len(m.Apps) > maxApps {
			fail(fmt.Sprintf("a macro names at most %d apps", maxApps))
			continue
		}
		if m.Trigger != "" {
			if _, ok := TriggerCode(m.Trigger); !ok {
				fail(fmt.Sprintf("%q is not a trigger; use f13 to f24", m.Trigger))
				continue
			}
			// One key may start a macro per set of apps, and one for the
			// rest.
			apps := slices.Clone(m.Apps)
			slices.Sort(apps)
			key := m.Trigger + "|" + strings.Join(apps, ",")
			if other, dup := seen[key]; dup {
				if len(apps) == 0 {
					fail(fmt.Sprintf("%s already starts %q", m.Trigger, other))
				} else {
					fail(fmt.Sprintf("%s already starts %q in these apps", m.Trigger, other))
				}
				continue
			}
			seen[key] = m.Name
		}
		if _, err := Parse(m.Steps, l); err != nil {
			fail(err.Error())
		}
	}
	return out
}

// Set replaces the macros, then starts or stops listening to match.
func (e *Engine) Set(cfg Config) {
	e.mu.Lock()
	e.cfg = cfg
	e.desktopAt = time.Time{}
	e.mu.Unlock()
	e.Rescan()
}

// Config returns the macros the engine has.
func (e *Engine) Config() Config {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.cfg
}

func (e *Engine) armed() bool {
	for _, m := range e.cfg.Macros {
		if m.Trigger != "" {
			return true
		}
	}
	return false
}

// Rescan opens trigger sources that appeared and forgets those that went.
// It listens only while some macro has a trigger, and keeps the virtual
// keyboard only while there is a macro to play.
func (e *Engine) Rescan() {
	e.mu.Lock()
	armed := e.armed()
	have := len(e.cfg.Macros) > 0
	e.mu.Unlock()

	var nodes []evdev.Node
	var findErr error
	if armed && e.hw.Find != nil {
		nodes, findErr = e.hw.Find()
	}
	present := map[string]evdev.Node{}
	for _, n := range nodes {
		present[n.Path] = n
	}

	e.mu.Lock()
	for path, l := range e.listeners {
		if _, ok := present[path]; !ok {
			delete(e.listeners, path)
			l.src.Close()
		}
	}
	var fresh []evdev.Node
	for path, n := range present {
		if _, ok := e.listeners[path]; !ok {
			fresh = append(fresh, n)
		}
	}
	e.inputErr = ""
	if findErr != nil {
		e.inputErr = findErr.Error()
	}
	e.mu.Unlock()

	for _, n := range fresh {
		src, err := e.hw.Open(n.Path)
		if err != nil {
			e.mu.Lock()
			e.inputErr = err.Error()
			e.mu.Unlock()
			e.log.Warn("cannot read a mouse's keys", "node", n.Path, "err", err)
			continue
		}
		l := &listener{node: n, src: src}
		e.mu.Lock()
		e.listeners[n.Path] = l
		e.mu.Unlock()
		e.log.Info("listening for macro keys", "node", n.Path, "name", n.Name)
		e.wg.Go(func() { e.listen(l) })
	}

	if have {
		e.keyboard()
	} else {
		e.dropKeyboard()
	}
}

// listen reads one node until it fails or is closed. Only presses of F13
// to F24 are looked at; every other event is dropped as it is read.
func (e *Engine) listen(l *listener) {
	for {
		evs, err := l.src.Read()
		if err != nil {
			e.mu.Lock()
			if e.listeners[l.node.Path] == l {
				delete(e.listeners, l.node.Path)
			}
			e.mu.Unlock()
			if e.ctx.Err() == nil {
				e.log.Debug("stopped reading a mouse's keys", "node", l.node.Path, "err", err)
			}
			return
		}
		for _, ev := range evs {
			if ev.Type == evdev.EvKey && ev.Value == 1 && ev.Code >= keyF13 && ev.Code <= keyF24 {
				e.trigger(ev.Code)
			}
		}
	}
}

func (e *Engine) trigger(code uint16) {
	e.mu.Lock()
	focus := e.focus
	e.mu.Unlock()
	class := ""
	if focus != nil {
		class = focus()
	}
	e.mu.Lock()
	found := pick(e.cfg.Macros, code, class)
	e.mu.Unlock()
	if found == nil {
		return
	}
	if err := e.start(*found); err != nil {
		e.log.Info("a macro key was pressed but nothing played", "macro", found.Name, "err", err)
	}
}

// pick finds the macro a trigger starts in the app with this window class:
// the first naming the app, else the first naming none. With no app known
// only a macro naming none plays.
func pick(macros []Macro, code uint16, class string) *Macro {
	var general *Macro
	for i := range macros {
		m := macros[i]
		if c, ok := TriggerCode(m.Trigger); !ok || c != code {
			continue
		}
		if len(m.Apps) == 0 {
			if general == nil {
				general = &m
			}
			continue
		}
		if class == "" {
			continue
		}
		for _, a := range m.Apps {
			if matchClass(a, class) {
				return &m
			}
		}
	}
	return general
}

// maxApps bounds the apps a macro names.
const maxApps = 16

// matchClass matches a window class against a pattern where * stands for
// any run of characters, without regard to case.
func matchClass(pattern, class string) bool {
	pattern, class = strings.ToLower(strings.TrimSpace(pattern)), strings.ToLower(class)
	parts := strings.Split(pattern, "*")
	if len(parts) == 1 {
		return pattern == class
	}
	if !strings.HasPrefix(class, parts[0]) {
		return false
	}
	class = class[len(parts[0]):]
	for _, p := range parts[1 : len(parts)-1] {
		i := strings.Index(class, p)
		if i < 0 {
			return false
		}
		class = class[i+len(p):]
	}
	return strings.HasSuffix(class, parts[len(parts)-1])
}

// SetFocus gives the engine a way to learn the focused window's class, for
// macros limited to apps; it returns "" when no app is known.
func (e *Engine) SetFocus(focus func() string) {
	e.mu.Lock()
	e.focus = focus
	e.mu.Unlock()
}

// ErrBusy means another macro is still playing.
var ErrBusy = errors.New("another macro is still playing")

// Play plays the macro with this id or name now.
func (e *Engine) Play(idOrName string) error { return e.PlayAfter(idOrName, 0) }

// PlayAfter plays the macro with this id or name after a delay, such as
// the moment a panel needs to close and hand the keyboard back to the
// window that had it. A failure after the delay is reported as an event.
func (e *Engine) PlayAfter(idOrName string, delay time.Duration) error {
	e.mu.Lock()
	var found *Macro
	for i := range e.cfg.Macros {
		if m := e.cfg.Macros[i]; m.ID == idOrName || m.Name == idOrName {
			found = &m
			break
		}
	}
	e.mu.Unlock()
	if found == nil {
		return fmt.Errorf("no macro %q", idOrName)
	}
	m := *found
	if delay <= 0 {
		return e.start(m)
	}
	if e.ctx.Err() != nil {
		return context.Canceled
	}
	e.wg.Go(func() {
		if !e.sleep(delay) {
			return
		}
		if err := e.start(m); err != nil {
			e.notify("macro", report{m.ID, m.Name, StateFailed, err.Error()})
		}
	})
	return nil
}

// start compiles a macro for the layout in use now and plays it in the
// background.
func (e *Engine) start(m Macro) error {
	if e.ctx.Err() != nil {
		return context.Canceled
	}
	l, _ := e.layoutFor(e.Config().Layout)
	acts, err := Parse(m.Steps, l)
	if err != nil {
		return err
	}
	e.mu.Lock()
	if e.playing != "" {
		e.mu.Unlock()
		return ErrBusy
	}
	e.playing = m.ID
	e.mu.Unlock()
	e.wg.Go(func() { e.play(m, acts) })
	return nil
}

type report struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	State string `json:"state"`
	Error string `json:"error,omitempty"`
}

func (e *Engine) play(m Macro, acts []Action) {
	final := report{m.ID, m.Name, StateDone, ""}
	// The macro counts as finished, and another may start, only once every
	// key it pressed has been let go.
	defer func() {
		e.mu.Lock()
		e.playing = ""
		e.mu.Unlock()
		e.notify("macro", final)
	}()
	kb, fresh, err := e.keyboard()
	if err != nil {
		final.State, final.Error = StateFailed, err.Error()
		return
	}
	if fresh && !e.sleep(e.Settle) {
		final.State, final.Error = StateFailed, "stopped"
		return
	}
	e.notify("macro", report{m.ID, m.Name, StatePlaying, ""})
	held, err := e.run(kb, acts)
	for _, code := range slices.Backward(held) {
		kb.Key(code, false)
	}
	if err != nil {
		final.State, final.Error = StateFailed, err.Error()
	}
}

// errStopped means the engine closed while a macro played.
var errStopped = errors.New("stopped")

// run plays the actions and returns the keys still held when it ended.
func (e *Engine) run(kb Keyboard, acts []Action) (held []uint16, err error) {
	for _, a := range acts {
		if a.Wait > 0 {
			if !e.sleep(a.Wait) {
				return held, errStopped
			}
			continue
		}
		if err := kb.Key(a.Code, a.Down); err != nil {
			return held, err
		}
		if a.Down {
			if !slices.Contains(held, a.Code) {
				held = append(held, a.Code)
			}
		} else {
			held = remove(held, a.Code)
		}
		if !e.sleep(e.Gap) {
			return held, errStopped
		}
	}
	return held, nil
}

func remove(s []uint16, v uint16) []uint16 {
	for i, x := range s {
		if x == v {
			return append(s[:i], s[i+1:]...)
		}
	}
	return s
}

// sleep waits d, and reports false when the engine closed meanwhile.
func (e *Engine) sleep(d time.Duration) bool {
	if d <= 0 {
		return e.ctx.Err() == nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-e.ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// keyboard returns the virtual keyboard, creating it if there is none, and
// whether it was just created.
func (e *Engine) keyboard() (Keyboard, bool, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.kb != nil {
		return e.kb, false, nil
	}
	if e.hw.Keyboard == nil {
		e.kbErr = errors.New("this build has no virtual keyboard")
		return nil, false, e.kbErr
	}
	kb, err := e.hw.Keyboard()
	if err != nil {
		e.kbErr = err
		return nil, false, err
	}
	e.kb, e.kbErr = kb, nil
	return kb, true, nil
}

func (e *Engine) dropKeyboard() {
	e.mu.Lock()
	kb := e.kb
	busy := e.playing != ""
	if !busy {
		e.kb = nil
	}
	e.mu.Unlock()
	if kb != nil && !busy {
		kb.Close()
	}
}

// layoutTTL is how long a layout the desktop reported is trusted. The
// layout can be switched at any time, but a lookup per keystroke is not
// needed.
const layoutTTL = 5 * time.Second

// maxKeymaps bounds how many layouts are kept read.
const maxKeymaps = 16

// layoutFor resolves the configured layout: "auto" or "" asks the desktop,
// at most every layoutTTL; anything else names an XKB layout. When the
// layout cannot be read, text is typed as on a US keyboard and the note
// says why.
func (e *Engine) layoutFor(want string) (*Layout, string) {
	var names xkb.Names
	if want != "" && want != "auto" {
		layout, variant, err := xkb.ParseName(want)
		if err != nil {
			return US, err.Error() + ", so text is typed as on a US keyboard"
		}
		names = xkb.Names{Layout: layout, Variant: variant}
	} else {
		var ok bool
		names, ok = e.desktopLayout()
		if !ok {
			return US, "the desktop's keyboard layout is unknown, so text is typed as on a US keyboard"
		}
	}
	l, err := e.keymap(names)
	if err != nil {
		return US, fmt.Sprintf("the layout %s cannot be read (%v), so text is typed as on a US keyboard", display(names), err)
	}
	return l, ""
}

func display(n xkb.Names) string {
	if n.Variant != "" {
		return n.Layout + "(" + n.Variant + ")"
	}
	return n.Layout
}

func (e *Engine) desktopLayout() (xkb.Names, bool) {
	e.mu.Lock()
	if !e.desktopAt.IsZero() && time.Since(e.desktopAt) < layoutTTL {
		n, ok := e.desktop, e.desktopOK
		e.mu.Unlock()
		return n, ok
	}
	e.mu.Unlock()
	var n xkb.Names
	ok := false
	if e.hw.Layout != nil {
		ctx, cancel := context.WithTimeout(e.ctx, time.Second)
		var err error
		n, err = e.hw.Layout(ctx)
		cancel()
		ok = err == nil && n.Layout != ""
		if err != nil {
			e.log.Debug("the desktop did not say its keyboard layout", "err", err)
		}
	}
	e.mu.Lock()
	e.desktop, e.desktopOK, e.desktopAt = n, ok, time.Now()
	e.mu.Unlock()
	return n, ok
}

// keymap reads a layout once and keeps it.
func (e *Engine) keymap(n xkb.Names) (*Layout, error) {
	e.mu.Lock()
	r, ok := e.keymaps[n]
	e.mu.Unlock()
	if ok {
		return r.layout, r.err
	}
	load := e.hw.Keymap
	if load == nil {
		load = func(n xkb.Names) (*xkb.Keymap, error) { return xkb.Load(xkb.Roots(), n) }
	}
	km, err := load(n)
	if err == nil {
		r = keymapResult{layout: FromKeymap(km)}
	} else {
		r = keymapResult{err: err}
	}
	e.mu.Lock()
	if len(e.keymaps) >= maxKeymaps {
		clear(e.keymaps)
	}
	e.keymaps[n] = r
	e.mu.Unlock()
	return r.layout, r.err
}

// CheckLayout reports whether a layout setting can be typed with: "auto",
// or an XKB layout the system has.
func (e *Engine) CheckLayout(want string) error {
	if want == "" || want == "auto" {
		return nil
	}
	layout, variant, err := xkb.ParseName(want)
	if err != nil {
		return err
	}
	_, err = e.keymap(xkb.Names{Layout: layout, Variant: variant})
	return err
}

// Layout returns the layout the engine types with now: the configured one,
// or the desktop's.
func (e *Engine) Layout() *Layout {
	l, _ := e.layoutFor(e.Config().Layout)
	return l
}

// State is what the engine reports to the panel.
type State struct {
	Config Config `json:"config"`
	// Layout is the layout text is typed for, and Note says when that is a
	// guess.
	Layout string `json:"layout"`
	Note   string `json:"note,omitempty"`
	// Listening are the nodes triggers are read from.
	Listening []evdev.Node `json:"listening"`
	// InputError says why triggers cannot be read, KeyboardError why
	// nothing can be typed.
	InputError    string    `json:"inputError,omitempty"`
	KeyboardError string    `json:"keyboardError,omitempty"`
	Playing       string    `json:"playing,omitempty"`
	Problems      []Problem `json:"problems,omitempty"`
	Triggers      []string  `json:"triggers"`
}

// State reports the macros and how the engine is doing.
func (e *Engine) State() State {
	cfg := e.Config()
	l, note := e.layoutFor(cfg.Layout)
	s := State{Config: cfg, Layout: l.Name, Note: note, Listening: []evdev.Node{}, Problems: e.Check(cfg)}
	if s.Config.Macros == nil {
		s.Config.Macros = []Macro{}
	}
	for n := 13; n <= 24; n++ {
		s.Triggers = append(s.Triggers, fkey(n))
	}
	e.mu.Lock()
	for _, l := range e.listeners {
		s.Listening = append(s.Listening, l.node)
	}
	s.InputError = e.inputErr
	if e.kbErr != nil {
		s.KeyboardError = e.kbErr.Error()
	}
	s.Playing = e.playing
	e.mu.Unlock()
	sort.Slice(s.Listening, func(i, j int) bool { return s.Listening[i].Path < s.Listening[j].Path })
	return s
}

// Close stops listening, stops a macro that is playing with every key let
// go, and removes the virtual keyboard.
func (e *Engine) Close() {
	e.cancel()
	e.mu.Lock()
	for path, l := range e.listeners {
		delete(e.listeners, path)
		l.src.Close()
	}
	e.mu.Unlock()
	e.wg.Wait()
	e.mu.Lock()
	kb := e.kb
	e.kb = nil
	e.mu.Unlock()
	if kb != nil {
		kb.Close()
	}
}
