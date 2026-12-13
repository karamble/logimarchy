package daemon

import (
	"context"
	"time"

	"github.com/karamble/logimarchy/hidpp"
	"github.com/karamble/logimarchy/perkey"
)

// A flow is a per-key pattern that moves, which the keyboard cannot do by
// itself: the daemon draws it, a frame at a time, for as long as it runs.
// One ticker serves every keyboard. It looks twice a second whether a flow
// is wanted and draws at flowRate while one is, and it stands aside while a
// per-app rule's colour holds.

const (
	flowRate = 40 * time.Millisecond
	flowIdle = 500 * time.Millisecond
)

// flowClock is the time a flow is drawn at, the same for every frame and
// every keyboard, so a keyboard that reappears picks up where the others
// are.
func (d *Daemon) flowClock() time.Duration { return time.Since(d.started) }

// runFlows draws flows until ctx ends.
func (d *Daemon) runFlows(ctx context.Context) {
	t := time.NewTimer(flowIdle)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if d.drawFlows() {
			t.Reset(flowRate)
		} else {
			t.Reset(flowIdle)
		}
	}
}

// drawFlows draws one frame on every keyboard with a flow, and reports
// whether there was one to draw.
func (d *Daemon) drawFlows() bool {
	d.mu.Lock()
	kc := d.lightCfg.Keys
	ruled := d.apps.light != nil
	var boards []*actor
	for _, a := range d.actors {
		boards = append(boards, a)
	}
	d.mu.Unlock()
	if !kc.shows() || kc.Pattern == nil || kc.Pattern.Kind != perkey.PatternFlow || ruled {
		return false
	}
	now := d.flowClock()
	drew := false
	for _, a := range boards {
		snap := a.snapshot()
		if snap.PerKey == nil {
			continue
		}
		colors, err := d.keyColors(*snap.PerKey, *kc, now)
		if err != nil {
			continue
		}
		info := *snap.PerKey
		a.paint(func(c context.Context, dev *hidpp.Device) error {
			return perkey.Apply(c, dev, info, colors)
		})
		drew = true
	}
	return drew
}
