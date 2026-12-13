package daemon

import (
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/karamble/logimarchy/hidpp"
	"github.com/karamble/logimarchy/hidraw"
	"github.com/karamble/logimarchy/receiver"
)

// A receiver is one hidraw node carrying the devices paired with
// it. The daemon opens the node once, as a bus, switches the receiver's
// connection reports on and asks for every slot; each device that is online
// gets an actor of its own, just as a device on a cable does, and loses it
// when the receiver reports it gone. The slots are asked for again on every
// rescan, in case a report was missed.

// receiverState is one open receiver.
type receiverState struct {
	node hidraw.Node
	bus  *hidpp.Bus
	ctl  *hidpp.Device
	// slots holds the last report for each slot, kept under the daemon's
	// lock.
	slots map[byte]hidpp.Link
}

// ReceiverView is a receiver as the status reports it.
type ReceiverView struct {
	Node hidraw.Node `json:"node"`
	// Name is the kind of receiver, such as "Bolt receiver".
	Name  string     `json:"name"`
	Slots []SlotView `json:"slots"`
}

// SlotView is one paired slot.
type SlotView struct {
	Slot   byte   `json:"slot"`
	WPID   string `json:"wpid"`
	Kind   byte   `json:"kind"`
	Online bool   `json:"online"`
}

// slotKey names a wireless device's actor: the receiver's node and the slot.
func slotKey(path string, slot byte) string { return fmt.Sprintf("%s#%d", path, slot) }

// openReceiver opens a receiver that appeared and starts listening to it.
func (d *Daemon) openReceiver(ctx context.Context, n hidraw.Node) error {
	if d.opts.OpenBus == nil {
		return fmt.Errorf("receivers are not supported by this build")
	}
	bus, err := d.opts.OpenBus(n)
	if err != nil {
		return err
	}
	rs := &receiverState{
		node:  n,
		bus:   bus,
		ctl:   bus.Device(hidpp.Options{Index: hidpp.DeviceDirect, SoftwareID: hidpp.SoftwareIDDaemon, Registers: receiver.Registers}),
		slots: map[byte]hidpp.Link{},
	}
	d.mu.Lock()
	d.receivers[n.Path] = rs
	delete(d.denied, n.Path)
	d.mu.Unlock()
	d.log.Info("receiver arrived", "node", n.Path, "id", n.ID())
	go d.watchReceiver(ctx, rs)
	return nil
}

// watchReceiver switches the connection reports on, asks for the slots,
// and follows the reports until the receiver goes away.
func (d *Daemon) watchReceiver(ctx context.Context, rs *receiverState) {
	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	if err := receiver.EnableNotifications(cctx, rs.ctl); err != nil {
		d.log.Warn("switching a receiver's connection reports on failed", "node", rs.node.Path, "err", err)
	}
	d.askReceiver(cctx, rs)
	cancel()
	for {
		select {
		case <-ctx.Done():
			return
		case l, ok := <-rs.bus.Links():
			if !ok {
				return
			}
			d.slotReport(ctx, rs, l)
		}
	}
}

func (d *Daemon) askReceiver(ctx context.Context, rs *receiverState) {
	if err := receiver.Ask(ctx, rs.ctl); err != nil {
		d.log.Warn("asking a receiver for its slots failed", "node", rs.node.Path, "err", err)
	}
}

// slotReport starts an actor for a device that came online in a slot and
// stops the one of a device that went away.
func (d *Daemon) slotReport(ctx context.Context, rs *receiverState, l hidpp.Link) {
	key := slotKey(rs.node.Path, l.Slot)
	d.mu.Lock()
	prev, had := rs.slots[l.Slot]
	if l.WPID == 0 && had {
		// A device that went away is reported without its id.
		l.WPID = prev.WPID
	}
	rs.slots[l.Slot] = l
	a, running := d.actors[key]
	if !l.Online() && running {
		delete(d.actors, key)
	}
	d.mu.Unlock()

	switch {
	case l.Online() && !running:
		n := rs.node.InSlot(l.Slot, l.WPID)
		dev := d.attach(rs.bus, l.Slot)
		a := newActor(n, dev, d.log, func() { d.broadcastStatus() }, func() { d.Rescan() }, d.broadcast)
		a.light = d.lightUp
		d.mu.Lock()
		d.actors[key] = a
		d.mu.Unlock()
		d.log.Info("wireless device online", "node", rs.node.Path, "slot", l.Slot, "wpid", fmt.Sprintf("%04x", l.WPID))
		go a.run(ctx)
		d.broadcastStatus()
	case !l.Online() && running:
		d.log.Info("wireless device went away", "node", rs.node.Path, "slot", l.Slot)
		go a.stop()
		d.broadcastStatus()
	case !had || prev != l:
		d.broadcastStatus()
	}
}

// attach is the device in a slot, with the same allowlist a device on its
// own cable gets.
func (d *Daemon) attach(bus *hidpp.Bus, slot byte) *hidpp.Device {
	if d.opts.Attach != nil {
		return d.opts.Attach(bus, slot)
	}
	return bus.Device(hidpp.Options{Index: slot, SoftwareID: hidpp.SoftwareIDDaemon, Allow: hidpp.ReadOnly})
}

// closeReceiver stops the devices in a receiver's slots and closes it.
func (d *Daemon) closeReceiver(path string) {
	d.mu.Lock()
	rs := d.receivers[path]
	delete(d.receivers, path)
	var stop []*actor
	for slot := range rs.slots {
		key := slotKey(path, slot)
		if a, ok := d.actors[key]; ok {
			stop = append(stop, a)
			delete(d.actors, key)
		}
	}
	d.mu.Unlock()
	for _, a := range stop {
		a.stop()
	}
	rs.bus.Close()
	d.log.Info("receiver gone", "node", path)
}

// receiverViews lists the open receivers and their slots. Called with the
// daemon's lock held.
func (d *Daemon) receiverViews() []ReceiverView {
	var out []ReceiverView
	for _, rs := range d.receivers {
		v := ReceiverView{Node: rs.node, Name: hidraw.ReceiverName(rs.node.Product), Slots: []SlotView{}}
		for _, l := range rs.slots {
			v.Slots = append(v.Slots, SlotView{Slot: l.Slot, WPID: fmt.Sprintf("%04x", l.WPID), Kind: l.Kind(), Online: l.Online()})
		}
		sort.Slice(v.Slots, func(i, j int) bool { return v.Slots[i].Slot < v.Slots[j].Slot })
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Node.Path < out[j].Node.Path })
	return out
}
