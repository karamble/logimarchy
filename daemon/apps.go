package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"time"

	"github.com/karamble/logimarchy/apps"
	"github.com/karamble/logimarchy/hidpp"
	"github.com/karamble/logimarchy/lighting"
	"github.com/karamble/logimarchy/onboard"
	"github.com/karamble/logimarchy/proto"
)

// Per-app profiles: while a window of an application has the focus, the
// mouse uses the profile a rule names for it, and the lights may take a
// colour of their own. Everything a rule does is for now only: a profile
// is selected, never written, and a rule's colour goes to no device's
// memory. Nothing watches the focus unless the setting is on.

const appsFile = "apps.json"

// focusSettle is how long the focus has to stay on a window before its
// rule is applied, so switching through windows does not switch the mouse
// at every step.
const focusSettle = 150 * time.Millisecond

// appState is what the per-app rules are doing, kept under the daemon's
// lock.
type appState struct {
	set *apps.Set
	// stop ends the focus watcher; nil while none runs.
	stop context.CancelFunc
	// window is the focused window, and rule the rule that matched it.
	window apps.Window
	rule   *apps.Rule
	// before is the profile the mouse was on when a rule first switched
	// it, which it goes back to when no rule applies; 0 when no rule has.
	before int
	// light is a rule's colour, shown over the chosen lighting.
	light *lighting.Effect
	// lastErr is the last failure applying a rule.
	lastErr string
	// resting is set while the panel is open: the rules step aside, so
	// what the panel changes shows on the devices, and the focus is only
	// noted until they come back.
	resting bool
}

func (d *Daemon) loadApps() {
	if d.opts.Store == nil {
		return
	}
	b, err := d.opts.Store.Read(appsFile, 0o600)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			d.log.Warn("reading the per-app rules failed", "err", err)
		}
		return
	}
	var c apps.Config
	if err := json.Unmarshal(b, &c); err != nil {
		d.log.Warn("the per-app rules do not parse", "err", err)
		return
	}
	set, err := apps.Compile(c, 0)
	if err != nil {
		d.log.Warn("the per-app rules are not valid", "err", err)
		return
	}
	d.mu.Lock()
	d.apps.set = set
	d.mu.Unlock()
}

func (d *Daemon) saveApps(c apps.Config) error {
	if d.opts.Store == nil {
		return errors.New("no config directory to keep the per-app rules in")
	}
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return d.opts.Store.Write(appsFile, append(b, '\n'), 0o600)
}

// syncWatcher starts watching the focus when per-app profiles are on and
// stops when they are off, putting the mouse and the lights back as they
// were before any rule.
func (d *Daemon) syncWatcher() {
	d.mu.Lock()
	on := d.settings.PerApp && d.opts.Focus != nil && d.runCtx != nil
	running := d.apps.stop != nil
	parent := d.runCtx
	if on && !running {
		ctx, cancel := context.WithCancel(parent)
		d.apps.stop = cancel
		d.mu.Unlock()
		d.log.Info("per-app profiles on: watching which window has the focus")
		go d.watchFocus(ctx)
		return
	}
	if !on && running {
		d.apps.stop()
		d.apps.stop = nil
		d.mu.Unlock()
		d.log.Info("per-app profiles off: no longer watching the focus")
		ctx, cancel := context.WithTimeout(parent, 10*time.Second)
		defer cancel()
		d.applyRule(ctx, nil)
		d.mu.Lock()
		d.apps.window = apps.Window{}
		d.mu.Unlock()
		return
	}
	d.mu.Unlock()
}

// watchFocus applies the rules to each window that keeps the focus for a
// moment.
func (d *Daemon) watchFocus(ctx context.Context) {
	ch := d.opts.Focus(ctx)
	settle := time.NewTimer(time.Hour)
	settle.Stop()
	var pending apps.Window
	for {
		select {
		case <-ctx.Done():
			settle.Stop()
			return
		case w, ok := <-ch:
			if !ok {
				return
			}
			// A layer such as this panel taking the keyboard, or an empty
			// workspace, leaves no window focused; the last one's rule
			// stays.
			if w.Class == "" {
				continue
			}
			pending = w
			settle.Reset(focusSettle)
		case <-settle.C:
			d.mu.Lock()
			d.apps.window = pending
			set := d.apps.set
			resting := d.apps.resting
			d.mu.Unlock()
			if resting {
				continue
			}
			var rule *apps.Rule
			if r, ok := set.Match(pending); ok {
				rule = &r
			}
			d.applyRule(ctx, rule)
		}
	}
}

// applyRule switches to what rule asks for, or with nil back to what
// applies when no rule does.
func (d *Daemon) applyRule(ctx context.Context, rule *apps.Rule) {
	d.mu.Lock()
	cfg := apps.Config{}
	if d.apps.set != nil {
		cfg = d.apps.set.Config()
	}
	prev := d.apps.rule
	before := d.apps.before
	d.apps.rule = rule
	window := d.apps.window
	d.mu.Unlock()

	var errs []string
	// The profile.
	mouse := d.firstMouse()
	if mouse != nil {
		snap := mouse.snapshot()
		current := snap.Onboard.Profile
		target := 0
		switch {
		case rule != nil && rule.Profile > 0:
			// Remember where the mouse came from, the first time a rule
			// moves it.
			if before == 0 {
				before = current
			}
			target = rule.Profile
		case cfg.Default > 0:
			target, before = cfg.Default, 0
		default:
			// Back to the profile from before the rules, if one moved it.
			target, before = before, 0
		}
		if target > 0 && target != current {
			sctx, cancel := context.WithTimeout(ctx, 5*time.Second)
			err := mouse.do(sctx, func(c context.Context, dev *hidpp.Device) error {
				return onboard.SelectProfile(c, dev, target)
			})
			cancel()
			if err != nil {
				errs = append(errs, fmt.Sprintf("switching to profile %d: %v", target, err))
			}
		}
	}

	// The lights.
	var light *lighting.Effect
	if rule != nil && rule.Light != nil {
		l := *rule.Light
		light = &l
	}
	d.mu.Lock()
	d.apps.before = before
	changedLight := !sameLight(d.apps.light, light)
	d.apps.light = light
	d.mu.Unlock()
	if changedLight {
		if err := d.lightAll(ctx, ""); err != nil {
			errs = append(errs, "lighting: "+err.Error())
		}
	}

	d.mu.Lock()
	d.apps.lastErr = strings.Join(errs, "; ")
	d.mu.Unlock()
	if len(errs) > 0 {
		d.log.Warn("applying a per-app rule failed", "err", d.apps.lastErr)
	}
	if !sameRule(prev, rule) || len(errs) > 0 {
		d.broadcast("app", d.appView(window, rule))
	}
}

func sameLight(a, b *lighting.Effect) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func sameRule(a, b *apps.Rule) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.ID == b.ID
}

// firstMouse is the actor of the first device with onboard profiles.
func (d *Daemon) firstMouse() *actor {
	d.mu.Lock()
	defer d.mu.Unlock()
	var best *actor
	var bestPath string
	for path, a := range d.actors {
		if a.snapshot().Onboard == nil {
			continue
		}
		if best == nil || path < bestPath {
			best, bestPath = a, path
		}
	}
	return best
}

// rest steps the rules aside while the panel is open, putting the mouse
// and the lights back as they are without a rule, and brings them back,
// judging the focused window again, when it closes.
func (d *Daemon) rest(ctx context.Context, on bool) {
	d.mu.Lock()
	was := d.apps.resting
	d.apps.resting = on
	watching := d.apps.stop != nil
	w, set := d.apps.window, d.apps.set
	d.mu.Unlock()
	if was == on || !watching {
		return
	}
	if on {
		d.applyRule(ctx, nil)
		return
	}
	var rule *apps.Rule
	if r, ok := set.Match(w); ok && w.Class != "" {
		rule = &r
	}
	d.applyRule(ctx, rule)
}

// appView is what the panel is told about the focus.
func (d *Daemon) appView(w apps.Window, rule *apps.Rule) map[string]any {
	d.mu.Lock()
	defer d.mu.Unlock()
	v := map[string]any{"window": w, "rule": nil, "watching": d.apps.stop != nil, "resting": d.apps.resting}
	if rule != nil {
		v["rule"] = map[string]any{"id": rule.ID, "name": rule.Name, "class": rule.Class}
	}
	if d.apps.lastErr != "" {
		v["error"] = d.apps.lastErr
	}
	return v
}

// mouseProfiles reports how many profiles the mouse has and which are on,
// or 0 when there is no mouse.
func (d *Daemon) mouseProfiles() (int, map[int]bool) {
	a := d.firstMouse()
	if a == nil {
		return 0, nil
	}
	snap := a.snapshot()
	on := map[int]bool{}
	for _, p := range snap.Onboard.Profiles {
		on[int(p.Sector)] = p.Enabled
	}
	return int(snap.Onboard.Description.ProfileCount), on
}

// appsOp answers apps.get and apps.set.
func (d *Daemon) appsOp(ctx context.Context, op string, args json.RawMessage) (any, error) {
	switch op {
	case "apps.get":
		return d.appsState(ctx), nil
	case "apps.rest":
		var a struct {
			On bool `json:"on"`
		}
		if err := json.Unmarshal(args, &a); err != nil {
			return nil, invalid("the arguments do not parse: %v", err)
		}
		d.rest(ctx, a.On)
		return d.appsState(ctx), nil
	case "apps.set":
		var c apps.Config
		if err := json.Unmarshal(args, &c); err != nil {
			return nil, invalid("the arguments do not parse: %v", err)
		}
		count, on := d.mouseProfiles()
		ids := map[string]bool{}
		for i := range c.Rules {
			r := &c.Rules[i]
			r.Class = strings.TrimSpace(r.Class)
			r.Name = strings.TrimSpace(r.Name)
			r.Title = strings.TrimSpace(r.Title)
			if r.ID == "" || ids[r.ID] || len(r.ID) > 16 {
				r.ID = newMacroID()
			}
			ids[r.ID] = true
		}
		set, err := apps.Compile(c, count)
		if err != nil {
			return nil, invalid("%v", err)
		}
		// The firmware will not select a profile that is off.
		for _, p := range append([]int{c.Default}, profilesOf(c.Rules)...) {
			if p > 0 && on != nil && !on[p] {
				return nil, invalid("profile %d is off; turn it on under Profiles first", p)
			}
		}
		if err := d.saveApps(c); err != nil {
			return nil, err
		}
		d.mu.Lock()
		d.apps.set = set
		watching := d.apps.stop != nil
		w := d.apps.window
		d.mu.Unlock()
		// The focused window is judged again by the new rules, unless they
		// are resting while the panel is open.
		d.mu.Lock()
		resting := d.apps.resting
		d.mu.Unlock()
		if watching && w.Class != "" && !resting {
			var rule *apps.Rule
			if r, ok := set.Match(w); ok {
				rule = &r
			}
			d.applyRule(ctx, rule)
		}
		st := d.appsState(ctx)
		d.broadcast("apps", st)
		return st, nil
	}
	return nil, &proto.Error{Kind: proto.KindUnsupported, Message: fmt.Sprintf("unknown op %q", op)}
}

func profilesOf(rules []apps.Rule) []int {
	var out []int
	for _, r := range rules {
		out = append(out, r.Profile)
	}
	return out
}

// appsState is the rules, what they are doing, and, while they are on,
// the open windows the panel offers to make rules for.
func (d *Daemon) appsState(ctx context.Context) map[string]any {
	d.mu.Lock()
	cfg := apps.Config{Rules: []apps.Rule{}}
	if d.apps.set != nil {
		cfg = d.apps.set.Config()
		if cfg.Rules == nil {
			cfg.Rules = []apps.Rule{}
		}
	}
	on := d.settings.PerApp
	w, rule := d.apps.window, d.apps.rule
	d.mu.Unlock()
	st := d.appView(w, rule)
	st["config"] = cfg
	st["enabled"] = on
	st["available"] = d.opts.Focus != nil
	windows := []apps.Window{}
	if on && d.opts.Windows != nil {
		wctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		if ws, err := d.opts.Windows(wctx); err == nil {
			windows = ws
		}
		cancel()
	}
	st["windows"] = windows
	return st
}

// ruleLight is the colour a rule shows over the chosen lighting, if one
// holds.
func (d *Daemon) ruleLight() (lighting.Effect, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.apps.light == nil {
		return lighting.Effect{}, false
	}
	return *d.apps.light, true
}
