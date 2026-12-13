// Package receiver finds the devices paired with a receiver: LIGHTSPEED,
// Unifying, Nano or Bolt, which all do it the same way.
//
// A receiver speaks HID++ 1.0 itself: settings live in registers, and it
// reports each paired slot with a 0x41 notification, when the device in it
// connects or goes away, and for every slot when asked. Those reports are
// only sent while the receiver's wireless notifications are on, so they are
// switched on first, changing that one bit and leaving every other as
// another program set it. The devices themselves speak HID++ 2.0, each at
// its slot's index, through the receiver's node.
//
// The registers and flags follow OpenLogi's openlogi-hidpp receiver module
// (MIT OR Apache-2.0) and Solaar, which list devices the same way.
package receiver

import (
	"context"
	"errors"
	"time"

	"github.com/karamble/logimarchy/hidpp"
)

// Registers this package writes.
const (
	// RegNotifications holds the receiver's notification flags, 24 bits.
	RegNotifications = 0x00
	// RegConnections, written with 0x02, makes the receiver report every
	// paired slot.
	RegConnections = 0x02
)

// Registers is what a receiver's device may have written, for
// hidpp.Options.Registers.
var Registers = []byte{RegNotifications, RegConnections}

// flagWireless is the notification flag for 0x41 reports, the middle byte
// of the register's 24 bits.
const flagWireless = 0x01

// EnableNotifications switches the receiver's connection reports on,
// leaving its other flags as they are. A receiver that has them on already
// is not written to at all.
func EnableNotifications(ctx context.Context, d *hidpp.Device) error {
	v, err := d.ReadRegister(ctx, RegNotifications)
	if err != nil {
		return err
	}
	if v[1]&flagWireless != 0 {
		return nil
	}
	v[1] |= flagWireless
	return d.WriteRegister(ctx, RegNotifications, v)
}

// Ask makes the receiver report every paired slot on the bus's Links,
// online or not.
func Ask(ctx context.Context, d *hidpp.Device) error {
	return d.WriteRegister(ctx, RegConnections, [3]byte{0x02, 0, 0})
}

// ErrReportsOff means the receiver's connection reports are off, so it
// cannot be asked for its slots without switching them on.
var ErrReportsOff = errors.New("receiver: its connection reports are off; the daemon switches them on")

// List asks for every slot without changing a setting and returns the
// reports that arrive until none has for quiet. A receiver whose
// connection reports are off answers ErrReportsOff.
func List(ctx context.Context, d *hidpp.Device, links <-chan hidpp.Link, quiet time.Duration) ([]hidpp.Link, error) {
	v, err := d.ReadRegister(ctx, RegNotifications)
	if err != nil {
		return nil, err
	}
	if v[1]&flagWireless == 0 {
		return nil, ErrReportsOff
	}
	if err := Ask(ctx, d); err != nil {
		return nil, err
	}
	seen := map[byte]hidpp.Link{}
	t := time.NewTimer(quiet)
	defer t.Stop()
	for {
		select {
		case l, ok := <-links:
			if !ok {
				return sorted(seen), nil
			}
			seen[l.Slot] = l
			t.Reset(quiet)
		case <-t.C:
			return sorted(seen), nil
		case <-ctx.Done():
			return sorted(seen), ctx.Err()
		}
	}
}

func sorted(m map[byte]hidpp.Link) []hidpp.Link {
	var out []hidpp.Link
	for slot := byte(1); slot <= 6; slot++ {
		if l, ok := m[slot]; ok {
			out = append(out, l)
		}
	}
	return out
}
