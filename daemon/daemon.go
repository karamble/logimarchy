// Package daemon owns the devices for as long as the plugin runs.
//
// Each reachable Logitech HID++ interface gets an actor: a goroutine that
// holds the device open, did the probe when it arrived, and is the only
// thing that talks to it, so requests from the panel, the command line and
// the device's own notifications never interleave on the wire. The daemon
// rescans when udev reports a hidraw device coming or going, every few
// seconds as a fallback, and after a resume, because a device that slept
// can come back with its volatile settings gone.
//
// Every client connected to the daemon, the panel over stdin and stdout or
// the command line over the socket, is a session. Sessions get the same
// events, and the same ops answer them.
package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/karamble/logimarchy/apps"
	"github.com/karamble/logimarchy/hidpp"
	"github.com/karamble/logimarchy/hidraw"
	"github.com/karamble/logimarchy/macro"
	"github.com/karamble/logimarchy/onboard"
	"github.com/karamble/logimarchy/probe"
	"github.com/karamble/logimarchy/proto"
	"github.com/karamble/logimarchy/store"
	"github.com/karamble/logimarchy/udev"
)

// Options configure a Daemon. Scan and Open are the hardware; tests replace
// them with fakes.
type Options struct {
	Version string
	Scan    func() ([]hidraw.Node, error)
	Open    func(hidraw.Node) (*hidpp.Device, error)
	// OpenBus opens a receiver's node, and Attach makes the device in one
	// of its slots, with the allowlist Open gives a device on a cable.
	// Without OpenBus, receivers are left alone.
	OpenBus func(hidraw.Node) (*hidpp.Bus, error)
	Attach  func(*hidpp.Bus, byte) *hidpp.Device
	// Others lists the other programs running that drive the devices; nil
	// reads /proc.
	Others func() []string
	// Grant says what adding a node the user may not open takes: the rule
	// for it and the command that installs it, or why there is none.
	// Optional.
	Grant func(hidraw.Node) (*udev.Grant, string)
	// LegacyState reports the old rule an earlier guide had users
	// install, which opens every Logitech interface, or nil when it is
	// gone; and then the nodes that keep the access it gave until their
	// device is plugged in again. Optional.
	LegacyState func() (*udev.Legacy, []string)
	// Outdated lists device rules an earlier version wrote, with the
	// command that rewrites each. Optional.
	Outdated func() []udev.Outdated
	// CanOpen says whether the user may still open a node, without
	// opening it. A device held open whose access was taken back is let
	// go of, so it shows as not added rather than working on a handle
	// opened before. Optional.
	CanOpen func(hidraw.Node) error
	Log     *slog.Logger
	// PollEvery is the fallback rescan interval. Zero means ten seconds.
	PollEvery time.Duration
	// Store is the config directory, where backups taken before a write go.
	// Without one nothing is written to a device.
	Store *store.Dir
	// ThemeDir overrides where the active Omarchy theme is read from.
	ThemeDir string
	// Macros is how host macros reach the machine. Left zero, macros can
	// be set but neither listen nor type.
	Macros macro.Hardware
	// Focus watches which window has the focus, for per-app profiles, and
	// Windows lists the open ones. It is only called while per-app
	// profiles are switched on. Without it they are unavailable.
	Focus   func(context.Context) <-chan apps.Window
	Windows func(context.Context) ([]apps.Window, error)
}

// Device is one interface as the daemon reports it.
type Device struct {
	probe.Device
	// Key names the device in requests. It is the USB id and the unit id,
	// which survive a replug, where the node path does not.
	Key string `json:"key"`
	// Access is "ok", "denied" when the user may not open the node, or
	// "error" when opening it failed for another reason.
	Access string `json:"access"`
	// Add is what adding a denied device takes, or AddError why no rule
	// can be built for it.
	Add      *udev.Grant `json:"add,omitempty"`
	AddError string      `json:"addError,omitempty"`
	// Tier says how far writing the device's memory is trusted: verified,
	// accepted by the user or by a passing self-test, or untested.
	Tier  string `json:"tier,omitempty"`
	Error string `json:"error,omitempty"`
}

// Status is the daemon's whole state, sent after every change.
type Status struct {
	Version  string   `json:"version"`
	Protocol int      `json:"protocol"`
	Devices  []Device `json:"devices"`
	// LegacyRule is the old rule that opens every Logitech interface,
	// while it is still installed, with the command that takes it out.
	LegacyRule *udev.Legacy `json:"legacyRule,omitempty"`
	// Lingering are the nodes that, once the old rule is gone, keep the
	// access it gave until their device is plugged in again.
	Lingering []string `json:"lingering,omitempty"`
	// OutdatedRules are device rules an earlier version wrote, which can
	// open more than this version's would, with the command that rewrites
	// each.
	OutdatedRules []udev.Outdated `json:"outdatedRules,omitempty"`
	// Receivers are the receivers and their slots; the devices
	// online in them are among Devices.
	Receivers []ReceiverView `json:"receivers,omitempty"`
	// Others are programs running that drive the same devices; while any
	// runs, nothing is written to a device's memory.
	Others []string          `json:"others,omitempty"`
	Ready  bool              `json:"ready"`
	Errors map[string]string `json:"errors,omitempty"`
}

// Daemon is the device owner. Create one with New and start it with Run.
type Daemon struct {
	opts Options
	log  *slog.Logger

	mu     sync.Mutex
	actors map[string]*actor // by node path, or node path and slot behind a receiver
	denied map[string]Device // nodes the user may not open, by path
	// legacy is the old rule as the last rescan found it, and lingering
	// the nodes that keep its access once it is gone.
	legacy    *udev.Legacy
	lingering []string
	// outdated are the device rules in an earlier form.
	outdated []udev.Outdated
	// receivers are the open receivers, by node path.
	receivers map[string]*receiverState
	sessions  map[*proto.Session]*outbox

	lightCfg LightingConfig
	themeRGB string

	macros *macro.Engine

	settings Settings
	apps     appState
	// runCtx is Run's context, which the focus watcher runs under.
	runCtx context.Context
	// started is when the daemon was made, the zero of every flow.
	started time.Time
	// gameMode is the keys a game lock disables.
	gameMode GameMode
	// consent holds the models and layouts accepted, by consentKey.
	consent map[string]Consent
	// othersSeen is the last look for other programs, taken at othersAt.
	othersSeen []string
	othersAt   time.Time

	rescanCh chan struct{}
}

// New returns a daemon that has not started yet.
func New(opts Options) *Daemon {
	if opts.PollEvery <= 0 {
		opts.PollEvery = 10 * time.Second
	}
	log := opts.Log
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	d := &Daemon{
		opts:      opts,
		log:       log,
		actors:    map[string]*actor{},
		denied:    map[string]Device{},
		receivers: map[string]*receiverState{},
		sessions:  map[*proto.Session]*outbox{},
		rescanCh:  make(chan struct{}, 1),
	}
	d.macros = macro.New(opts.Macros, log, d.broadcast)
	// Macros limited to apps need the focused app, which is known only
	// while per-app profiles watch the focus.
	d.macros.SetFocus(func() string {
		d.mu.Lock()
		defer d.mu.Unlock()
		if d.apps.stop == nil {
			return ""
		}
		return d.apps.window.Class
	})
	d.started = time.Now()
	return d
}

// Run scans, then keeps the device set current until ctx ends, and closes
// every device on the way out. hotplug, when not nil, signals that udev saw
// a hidraw device come or go; resume signals that the machine woke up.
func (d *Daemon) Run(ctx context.Context, hotplug, resume <-chan struct{}) {
	d.loadSettings()
	d.loadConsent()
	d.loadGameMode()
	d.loadLighting()
	d.refreshTheme()
	d.loadMacros()
	d.loadApps()
	d.mu.Lock()
	d.runCtx = ctx
	d.mu.Unlock()
	d.rescan(ctx)
	d.syncWatcher()
	go d.runFlows(ctx)
	poll := time.NewTicker(d.opts.PollEvery)
	defer poll.Stop()
	defer d.closeAll()
	defer d.macros.Close()
	for {
		select {
		case <-ctx.Done():
			return
		case <-poll.C:
			d.rescan(ctx)
		case <-hotplug:
			// udev may report a node before its permissions are applied;
			// a short settle avoids opening it a moment too early.
			d.settle(ctx, 300*time.Millisecond)
			d.rescan(ctx)
		case <-resume:
			d.log.Info("resumed from suspend, probing every device again")
			d.broadcast("resume", nil)
			d.settle(ctx, 2*time.Second)
			d.reprobeAll()
			d.rescan(ctx)
		case <-d.rescanCh:
			d.rescan(ctx)
		}
	}
}

func (d *Daemon) settle(ctx context.Context, wait time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(wait):
	}
}

// Rescan asks Run to rescan now.
func (d *Daemon) Rescan() {
	select {
	case d.rescanCh <- struct{}{}:
	default:
	}
}

// rescan opens what is new, drops what is gone and keeps the rest. The
// macro engine looks for its trigger keys at the same moments, since a
// mouse's input nodes come and go with its hidraw ones.
func (d *Daemon) rescan(ctx context.Context) {
	defer d.macros.Rescan()
	nodes, err := d.opts.Scan()
	if err != nil {
		d.log.Warn("scanning hidraw failed", "err", err)
		return
	}
	present := map[string]hidraw.Node{}
	for _, n := range nodes {
		present[n.Path] = n
	}

	var legacy *udev.Legacy
	var lingering []string
	if d.opts.LegacyState != nil {
		legacy, lingering = d.opts.LegacyState()
	}
	var outdated []udev.Outdated
	if d.opts.Outdated != nil {
		outdated = d.opts.Outdated()
	}

	changed := false
	d.mu.Lock()
	if (d.legacy == nil) != (legacy == nil) || (legacy != nil && d.legacy.Command != legacy.Command) || !slices.Equal(d.lingering, lingering) {
		d.legacy, d.lingering = legacy, lingering
		changed = true
	}
	if !slices.Equal(d.outdated, outdated) {
		d.outdated = outdated
		changed = true
	}
	var goneReceivers []string
	var known []*receiverState
	for path, rs := range d.receivers {
		switch {
		case !hasNode(present, path):
			goneReceivers = append(goneReceivers, path)
			changed = true
		case d.revoked(rs.node):
			d.log.Info("access to the receiver was taken back", "node", path)
			goneReceivers = append(goneReceivers, path)
			changed = true
		default:
			known = append(known, rs)
		}
	}
	for path, a := range d.actors {
		// A wireless device's actor belongs to its receiver.
		if a.node.Slot != 0 {
			continue
		}
		switch {
		case !hasNode(present, path):
			d.log.Info("device gone", "node", path, "id", a.node.ID())
		case d.revoked(a.node):
			// Opened before its access was taken back: let go of it, so
			// it is tried again below and shows as not added.
			d.log.Info("access to the device was taken back", "node", path, "id", a.node.ID())
		default:
			continue
		}
		delete(d.actors, path)
		go a.stop()
		changed = true
	}
	for path := range d.denied {
		if _, ok := present[path]; !ok {
			delete(d.denied, path)
			changed = true
		}
	}
	var fresh []hidraw.Node
	for path, n := range present {
		_, isActor := d.actors[path]
		_, isReceiver := d.receivers[path]
		if !isActor && !isReceiver {
			fresh = append(fresh, n)
		}
	}
	d.mu.Unlock()
	for _, path := range goneReceivers {
		d.closeReceiver(path)
	}
	// Receivers already open are asked for their slots again, in case a
	// report was missed.
	for _, rs := range known {
		actx, cancel := context.WithTimeout(ctx, 2*time.Second)
		d.askReceiver(actx, rs)
		cancel()
	}

	sort.Slice(fresh, func(i, j int) bool { return fresh[i].Path < fresh[j].Path })
	for _, n := range fresh {
		if n.Receiver {
			if err := d.openReceiver(ctx, n); err != nil {
				d.noteDenied(n, err)
				changed = true
			} else {
				changed = true
			}
			continue
		}
		dev, err := d.opts.Open(n)
		if err != nil {
			view := Device{Device: probe.Device{Node: n}, Access: "denied", Error: err.Error()}
			if _, ok := errors.AsType[*hidraw.AccessError](err); !ok {
				view.Access = "error"
			}
			d.mu.Lock()
			old, had := d.denied[n.Path]
			d.denied[n.Path] = view
			d.mu.Unlock()
			if !had || old.Error != view.Error {
				d.log.Warn("cannot open device", "node", n.Path, "err", err)
				changed = true
			}
			continue
		}
		a := newActor(n, dev, d.log, func() { d.broadcastStatus() }, func() { d.Rescan() }, d.broadcast)
		a.light = d.lightUp
		d.mu.Lock()
		delete(d.denied, n.Path)
		d.actors[n.Path] = a
		d.mu.Unlock()
		d.log.Info("device arrived", "node", n.Path, "id", n.ID())
		go a.run(ctx)
		changed = true
	}
	if changed {
		d.broadcastStatus()
	}
}

func hasNode(present map[string]hidraw.Node, path string) bool {
	_, ok := present[path]
	return ok
}

// revoked reports whether the user may no longer open a node the daemon
// holds open. Called with the daemon's lock held.
func (d *Daemon) revoked(n hidraw.Node) bool {
	if d.opts.CanOpen == nil {
		return false
	}
	_, denied := errors.AsType[*hidraw.AccessError](d.opts.CanOpen(n))
	return denied
}

func (d *Daemon) reprobeAll() {
	d.mu.Lock()
	actors := make([]*actor, 0, len(d.actors))
	for _, a := range d.actors {
		actors = append(actors, a)
	}
	d.mu.Unlock()
	for _, a := range actors {
		a.reprobe()
	}
}

func (d *Daemon) closeAll() {
	d.mu.Lock()
	actors := d.actors
	d.actors = map[string]*actor{}
	receivers := d.receivers
	d.receivers = map[string]*receiverState{}
	d.mu.Unlock()
	var wg sync.WaitGroup
	for _, a := range actors {
		// Each actor ends on its own when the daemon's context does, and
		// hands back what it took over first, which needs the device
		// still open; one that is busy is stopped after a moment anyway.
		wg.Go(func() {
			select {
			case <-a.finished:
			case <-time.After(2 * time.Second):
			}
			a.stop()
		})
	}
	wg.Wait()
	for _, rs := range receivers {
		rs.bus.Close()
	}
}

// noteDenied records a node that could not be opened.
func (d *Daemon) noteDenied(n hidraw.Node, err error) {
	view := Device{Device: probe.Device{Node: n}, Access: "denied", Error: err.Error()}
	if _, ok := errors.AsType[*hidraw.AccessError](err); !ok {
		view.Access = "error"
	}
	d.mu.Lock()
	d.denied[n.Path] = view
	d.mu.Unlock()
	d.log.Warn("cannot open device", "node", n.Path, "err", err)
}

// Status returns the current state.
func (d *Daemon) Status() Status {
	// Key bindings are shown by the character they type on the desktop's
	// layout, looked up before the lock is taken since that can ask
	// Hyprland.
	layout := d.macros.Layout()
	others := d.runningOthers()
	d.mu.Lock()
	defer d.mu.Unlock()
	s := Status{Version: d.opts.Version, Protocol: proto.Version, Devices: []Device{}, Ready: true, Others: others}
	for _, a := range d.actors {
		snap := a.snapshot()
		s.Devices = append(s.Devices, Device{Device: shownBindings(snap, layout), Key: keyOf(snap), Access: "ok", Tier: d.tierLocked(snap)})
	}
	for _, v := range d.denied {
		v.Key = keyOf(v.Device)
		if v.Access == "denied" && d.opts.Grant != nil {
			v.Add, v.AddError = d.opts.Grant(v.Node)
		}
		s.Devices = append(s.Devices, v)
		s.Ready = false
	}
	s.Receivers = d.receiverViews()
	sort.Slice(s.Devices, func(i, j int) bool { return s.Devices[i].Node.Path < s.Devices[j].Node.Path })
	s.LegacyRule = d.legacy
	s.Lingering = d.lingering
	s.OutdatedRules = d.outdated
	return s
}

// outbox queues events for one session, so a client that stops reading, such
// as a stalled watch in a terminal, delays nobody else. A client that falls
// too far behind loses its events rather than holding up the daemon.
type outbox struct {
	ch   chan event
	once sync.Once
}

type event struct {
	name string
	data any
}

const outboxSize = 64

// Attach registers a session for events and queues it the current state.
// The returned function detaches it.
func (d *Daemon) Attach(s *proto.Session) func() {
	box := &outbox{ch: make(chan event, outboxSize)}
	go func() {
		for ev := range box.ch {
			if err := s.Emit(ev.name, ev.data); err != nil {
				d.log.Debug("a session stopped taking events", "err", err)
			}
		}
	}()
	d.mu.Lock()
	d.sessions[s] = box
	d.mu.Unlock()
	box.ch <- event{"status", d.Status()}
	return func() {
		d.mu.Lock()
		delete(d.sessions, s)
		d.mu.Unlock()
		box.once.Do(func() { close(box.ch) })
	}
}

func (d *Daemon) broadcastStatus() { d.broadcast("status", d.Status()) }

func (d *Daemon) broadcast(name string, data any) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, box := range d.sessions {
		select {
		case box.ch <- event{name, data}:
		default:
			d.log.Warn("a session is not keeping up; dropping an event for it", "event", name)
		}
	}
}

// keyOf names a device for requests: its USB id and unit id, or its node
// path when the device has not said its unit id.
func keyOf(p probe.Device) string {
	if p.Info != nil && p.Info.UnitID != "" {
		return p.Node.USBID + "/" + p.Info.UnitID
	}
	return p.Node.Path
}

// actorFor finds the actor whose device has key.
func (d *Daemon) actorFor(key string) *actor {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, a := range d.actors {
		if keyOf(a.snapshot()) == key {
			return a
		}
	}
	return nil
}

// onDevice decodes args into v, finds the device *key names, and runs fn on
// its actor. The reply is the daemon's status after the change.
func (d *Daemon) onDevice(ctx context.Context, args json.RawMessage, v any, key *string, fn func(context.Context, *hidpp.Device) error) (any, error) {
	if len(args) > 0 {
		if err := json.Unmarshal(args, v); err != nil {
			return nil, &proto.Error{Kind: proto.KindInvalid, Message: "the arguments do not parse: " + err.Error()}
		}
	}
	a := d.actorFor(*key)
	if a == nil {
		return nil, &proto.Error{Kind: "no_device", Message: fmt.Sprintf("no device %q is connected", *key)}
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := a.do(ctx, fn); err != nil {
		if perr, ok := errors.AsType[*proto.Error](err); ok {
			return nil, perr
		}
		if herr, ok := errors.AsType[*hidpp.Error](err); ok {
			return nil, &proto.Error{Kind: "device_error", Message: herr.Error()}
		}
		return nil, err
	}
	return d.Status(), nil
}

// Dispatch answers one request. It is the proto.Handler for every session.
func (d *Daemon) Dispatch(ctx context.Context, op string, args json.RawMessage) (any, error) {
	switch op {
	case "ping":
		return map[string]any{"pong": true, "version": d.opts.Version}, nil
	case "status":
		return d.Status(), nil
	case "rescan":
		d.Rescan()
		return map[string]bool{"queued": true}, nil
	case "mouse.profile.select":
		var a struct {
			Device  string `json:"device"`
			Profile int    `json:"profile"`
		}
		return d.onDevice(ctx, args, &a, &a.Device, func(c context.Context, dev *hidpp.Device) error {
			return onboard.SelectProfile(c, dev, a.Profile)
		})
	case "mouse.dpi.select":
		var a struct {
			Device string `json:"device"`
			Index  int    `json:"index"`
		}
		return d.onDevice(ctx, args, &a, &a.Device, func(c context.Context, dev *hidpp.Device) error {
			if err := d.checkDPIStep(a.Device, a.Index); err != nil {
				return err
			}
			return onboard.SelectDPIIndex(c, dev, a.Index)
		})
	case "mouse.mode":
		var a struct {
			Device string `json:"device"`
			Mode   string `json:"mode"`
		}
		return d.onDevice(ctx, args, &a, &a.Device, func(c context.Context, dev *hidpp.Device) error {
			switch a.Mode {
			case "onboard":
				return onboard.SetMode(c, dev, onboard.ModeOnboard)
			case "host":
				return onboard.SetMode(c, dev, onboard.ModeHost)
			}
			return &proto.Error{Kind: proto.KindInvalid, Message: fmt.Sprintf("mode %q is neither onboard nor host", a.Mode)}
		})
	case "catalog":
		return onboard.Catalog(), nil
	case "lighting.get", "lighting.set", "lighting.save", "lighting.brightness", "theme.changed", "keys.layout", "keys.set", "keys.clear", "keys.mode":
		return d.lightingOp(ctx, op, args)
	case "macros.get", "macros.set", "macros.play":
		return d.macrosOp(ctx, op, args)
	case "settings.get", "settings.set":
		return d.settingsOp(op, args)
	case "apps.get", "apps.set", "apps.rest":
		return d.appsOp(ctx, op, args)
	case "gamemode.get", "gamemode.set":
		return d.gameModeOp(ctx, op, args)
	case "mouse.identify":
		var a struct {
			Device string `json:"device"`
			On     bool   `json:"on"`
		}
		return d.withDevice(ctx, args, &a, &a.Device, 10*time.Second, func(c context.Context, dev *hidpp.Device, p probe.Device) (any, error) {
			return d.identify(c, dev, a.Device, a.On)
		})
	case "check":
		var a struct {
			Device string `json:"device"`
		}
		return d.withDevice(ctx, args, &a, &a.Device, 30*time.Second, func(c context.Context, dev *hidpp.Device, p probe.Device) (any, error) {
			if p.Onboard == nil {
				return nil, &proto.Error{Kind: proto.KindUnsupported, Message: "this device has no onboard profiles"}
			}
			return onboard.Check(c, dev)
		})
	case "mouse.selftest":
		var a struct {
			Device string `json:"device"`
		}
		return d.withDevice(ctx, args, &a, &a.Device, 3*time.Minute, func(c context.Context, dev *hidpp.Device, p probe.Device) (any, error) {
			return d.selfTest(c, dev, p)
		})
	case "mouse.backups":
		var a struct {
			Device string `json:"device"`
		}
		return d.withDevice(ctx, args, &a, &a.Device, 10*time.Second, func(c context.Context, dev *hidpp.Device, p probe.Device) (any, error) {
			return d.backups(p)
		})
	case "mouse.restore", "mouse.undo":
		var a struct {
			Device string `json:"device"`
			Backup string `json:"backup"`
			Accept bool   `json:"accept"`
		}
		return d.withDevice(ctx, args, &a, &a.Device, 2*time.Minute, func(c context.Context, dev *hidpp.Device, p probe.Device) (any, error) {
			if p.Onboard == nil {
				return nil, &proto.Error{Kind: proto.KindUnsupported, Message: "this device has no onboard profiles"}
			}
			if op == "mouse.undo" {
				return d.undo(c, dev, p, a.Accept)
			}
			return d.restore(c, dev, p, a.Backup, a.Accept)
		})
	case "mouse.macro.store":
		var a storeArgs
		return d.withDevice(ctx, args, &a, &a.Device, 2*time.Minute, func(c context.Context, dev *hidpp.Device, p probe.Device) (any, error) {
			if p.Onboard == nil {
				return nil, &proto.Error{Kind: proto.KindUnsupported, Message: "this device has no onboard profiles"}
			}
			return d.storeMacro(c, dev, p, a)
		})
	case "mouse.profile.edit":
		var a editArgs
		return d.withDevice(ctx, args, &a, &a.Device, 2*time.Minute, func(c context.Context, dev *hidpp.Device, p probe.Device) (any, error) {
			res, err := d.editProfile(c, dev, p, a)
			if err != nil {
				return nil, err
			}
			return res, nil
		})
	default:
		return nil, &proto.Error{Kind: proto.KindUnsupported, Message: fmt.Sprintf("unknown op %q", op)}
	}
}

// checkDPIStep refuses a DPI slot the active profile does not use, saying
// so in steps counted from 1, as the panel and the command line show them.
func (d *Daemon) checkDPIStep(key string, index int) error {
	a := d.actorFor(key)
	if a == nil {
		return nil
	}
	p := a.snapshot()
	if p.Onboard == nil {
		return nil
	}
	for _, prof := range p.Onboard.Profiles {
		if int(prof.Sector) != p.Onboard.Profile {
			continue
		}
		used := 0
		for _, v := range prof.DPI {
			if v > 0 {
				used++
			}
		}
		if index < 0 || index >= used {
			return &proto.Error{Kind: proto.KindInvalid, Message: fmt.Sprintf("there is no DPI step %d: profile %d has %d", index+1, prof.Sector, used)}
		}
	}
	return nil
}

// identifyFor is how long identify mode runs before it stops on its own,
// so a panel closed mid-identify does not leave the spy running.
const identifyFor = time.Minute

// identify starts or stops the button spy. While it runs, every press of a
// physical button arrives as a buttons event naming it.
func (d *Daemon) identify(ctx context.Context, dev *hidpp.Device, key string, on bool) (any, error) {
	if !on {
		return map[string]bool{"on": false}, onboard.StopSpy(ctx, dev)
	}
	if err := onboard.StartSpy(ctx, dev); err != nil {
		if errors.Is(err, hidpp.ErrNotSupported) {
			return nil, &proto.Error{Kind: proto.KindUnsupported, Message: "this device has no button spy, so buttons cannot be identified"}
		}
		return nil, err
	}
	time.AfterFunc(identifyFor, func() {
		if a := d.actorFor(key); a != nil {
			sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = a.do(sctx, func(c context.Context, dev *hidpp.Device) error { return onboard.StopSpy(c, dev) })
		}
	})
	return map[string]any{"on": true, "seconds": int(identifyFor.Seconds())}, nil
}

// withDevice is onDevice for ops that answer with their own result and need
// the device's probe: it decodes args into v, finds the device *key names,
// and runs fn on its actor within timeout. A write op re-probes the device
// afterwards, so the status shows what is now in its memory.
func (d *Daemon) withDevice(ctx context.Context, args json.RawMessage, v any, key *string, timeout time.Duration, fn func(context.Context, *hidpp.Device, probe.Device) (any, error)) (any, error) {
	if len(args) > 0 {
		if err := json.Unmarshal(args, v); err != nil {
			return nil, &proto.Error{Kind: proto.KindInvalid, Message: "the arguments do not parse: " + err.Error()}
		}
	}
	a := d.actorFor(*key)
	if a == nil {
		return nil, &proto.Error{Kind: "no_device", Message: fmt.Sprintf("no device %q is connected", *key)}
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var out any
	err := a.do(ctx, func(c context.Context, dev *hidpp.Device) error {
		var err error
		out, err = fn(c, dev, a.snapshot())
		return err
	})
	a.reprobe()
	if err != nil {
		if perr, ok := errors.AsType[*proto.Error](err); ok {
			return nil, perr
		}
		if herr, ok := errors.AsType[*hidpp.Error](err); ok {
			return nil, &proto.Error{Kind: "device_error", Message: herr.Error()}
		}
		return nil, err
	}
	return out, nil
}
