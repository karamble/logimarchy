package daemon

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/karamble/logimarchy/hidpp"
	"github.com/karamble/logimarchy/hidraw"
	"github.com/karamble/logimarchy/lighting"
	"github.com/karamble/logimarchy/onboard"
	"github.com/karamble/logimarchy/probe"
)

// errGone means the device went away before a request reached it.
var errGone = errors.New("the device is gone")

// actor is the only goroutine that talks to one device.
type actor struct {
	node    hidraw.Node
	dev     *hidpp.Device
	log     *slog.Logger
	changed func()
	gone    func()
	emit    func(name string, data any)
	// light shows the chosen lighting on the device, for now. It runs after
	// every probe and every profile load, since loading a profile re-applies
	// the profile's own LED blocks over it.
	light func(context.Context, *hidpp.Device, probe.Device) error

	mu    sync.Mutex
	state probe.Device

	work     chan func(context.Context)
	painting atomic.Bool
	stopOnce sync.Once
	stopped  chan struct{}
	finished chan struct{}
}

func newActor(n hidraw.Node, dev *hidpp.Device, log *slog.Logger, changed, gone func(), emit func(string, any)) *actor {
	return &actor{
		emit:     emit,
		node:     n,
		dev:      dev,
		log:      log.With("node", n.Path, "id", n.ID()),
		changed:  changed,
		gone:     gone,
		state:    probe.Device{Node: n},
		work:     make(chan func(context.Context), 16),
		stopped:  make(chan struct{}),
		finished: make(chan struct{}),
	}
}

func (a *actor) snapshot() probe.Device {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.state
}

func (a *actor) probe(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	p := probe.Run(ctx, a.dev, a.node, false)
	a.mu.Lock()
	a.state = p
	a.mu.Unlock()
	if len(p.Errors) > 0 {
		a.log.Warn("probe incomplete", "errors", p.Errors)
	}
	a.relight(ctx, p)
	a.changed()
}

func (a *actor) relight(ctx context.Context, p probe.Device) {
	if a.light == nil || len(p.Lighting) == 0 {
		return
	}
	if err := a.light(ctx, a.dev, p); err != nil {
		a.log.Warn("setting the lighting failed", "err", err)
	}
}

// reprobe queues a fresh probe, as after a resume.
func (a *actor) reprobe() {
	select {
	case a.work <- a.probe:
	case <-a.stopped:
	default:
	}
}

func (a *actor) run(ctx context.Context) {
	defer close(a.finished)
	a.probe(ctx)
	notes := a.dev.Notifications()
	for {
		select {
		case <-ctx.Done():
			a.letGo()
			return
		case <-a.stopped:
			return
		case <-a.dev.Done():
			// Unplugged, or the node failed. Ask for a rescan, which
			// removes this actor and opens the device again if it is back.
			a.log.Info("device stopped answering", "err", a.dev.Err())
			a.gone()
			return
		case fn := <-a.work:
			fn(ctx)
		case n, ok := <-notes:
			if !ok {
				// Closed together with Done; stop selecting it so the loop
				// does not spin until Done is picked.
				notes = nil
				continue
			}
			a.notified(ctx, n)
		}
	}
}

// letGo hands back what the helper took over while it ran, when it stops
// with the device still there: the lighting of a newer device, which the
// firmware then shows and dims on its own again.
func (a *actor) letGo() {
	for _, z := range a.snapshot().Lighting {
		if z.Feature == "0x8071" {
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			if err := lighting.ReleaseRGB(ctx, a.dev); err != nil {
				a.log.Debug("handing the lighting back failed", "err", err)
			}
			return
		}
	}
}

// notified handles what the device reports on its own. A DPI or profile
// change from the mouse's own buttons arrives here, in onboard mode, and is
// re-read rather than trusted, since the event names a slot, not a DPI.
func (a *actor) notified(ctx context.Context, n hidpp.Notification) {
	a.mu.Lock()
	id, known := a.state.FeatureID(n.FeatureIndex)
	a.mu.Unlock()
	if known && id == onboard.SpyFeature && n.Function == 0 {
		a.emit("buttons", map[string]any{
			"device":  keyOf(a.snapshot()),
			"pressed": onboard.PressedButtons(n.Params),
			"raw":     fmt.Sprintf("% x", n.Params[:min(2, len(n.Params))]),
		})
		return
	}
	if !known || id != onboard.Feature {
		a.log.Debug("notification", "featureIndex", n.FeatureIndex, "function", n.Function)
		return
	}
	if _, ok := onboard.ParseEvent(n.Function, n.Params); !ok {
		return
	}
	a.refresh(ctx)
}

// refresh re-reads the live state and tells everyone what changed.
func (a *actor) refresh(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	a.mu.Lock()
	p := a.state
	if p.Onboard != nil {
		o := *p.Onboard
		p.Onboard = &o
	}
	if p.DPI != nil {
		d := *p.DPI
		p.DPI = &d
	}
	a.mu.Unlock()
	before := -1
	if p.Onboard != nil {
		before = p.Onboard.Profile
	}
	if err := probe.Live(ctx, a.dev, &p); err != nil {
		a.log.Warn("re-reading the live state failed", "err", err)
		return
	}
	a.mu.Lock()
	a.state = p
	a.mu.Unlock()
	if p.Onboard != nil && p.Onboard.Profile != before {
		a.relight(ctx, p)
	}
	live := map[string]any{"device": keyOf(p)}
	if p.DPI != nil {
		live["dpi"] = p.DPI.Current
	}
	if p.Onboard != nil {
		live["profile"] = p.Onboard.Profile
		live["dpiIndex"] = p.Onboard.DPIIndex
		live["mode"] = p.Onboard.Mode
	}
	a.emit("live", live)
	a.changed()
}

// do runs fn on the actor's goroutine, after anything queued before it, and
// returns its error. The live state is re-read afterwards, since fn changed
// the device.
func (a *actor) do(ctx context.Context, fn func(context.Context, *hidpp.Device) error) error {
	errc := make(chan error, 1)
	job := func(c context.Context) {
		err := fn(c, a.dev)
		if err == nil {
			a.refresh(c)
		}
		errc <- err
	}
	select {
	case a.work <- job:
	case <-a.stopped:
		return errGone
	case <-ctx.Done():
		return ctx.Err()
	}
	select {
	case err := <-errc:
		return err
	case <-a.finished:
		return errGone
	case <-ctx.Done():
		return ctx.Err()
	}
}

// paint runs fn on the actor's goroutine without waiting for it and
// without re-reading the device afterwards, for a frame of a flow. While a
// frame is still queued or drawing, another is dropped rather than queued,
// so a slow keyboard falls behind by frames, not by seconds.
func (a *actor) paint(fn func(context.Context, *hidpp.Device) error) {
	if !a.painting.CompareAndSwap(false, true) {
		return
	}
	job := func(c context.Context) {
		defer a.painting.Store(false)
		if err := fn(c, a.dev); err != nil {
			a.log.Debug("a frame was not drawn", "err", err)
		}
	}
	select {
	case a.work <- job:
	default:
		a.painting.Store(false)
	}
}

// stop closes the device and waits for the actor to finish.
func (a *actor) stop() {
	a.stopOnce.Do(func() {
		close(a.stopped)
		a.dev.Close()
	})
	select {
	case <-a.finished:
	case <-time.After(5 * time.Second):
		a.log.Warn("the actor did not stop in time")
	}
}
