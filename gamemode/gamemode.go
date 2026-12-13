// Package gamemode disables keyboard keys while a game runs: Super, Alt+Tab
// and the like, which a stray press would leave the game with. It uses the
// keyboard's DisableKeysByUsage feature, 0x4522, which takes keys by their
// HID usage.
//
// The functions follow OpenLogi's openlogi-hidpp feature
// disable_keys_by_usage.rs (MIT OR Apache-2.0): function 0 says how many
// keys can be disabled at once, 1 disables keys and 2 enables them, sixteen
// to a request and both adding to what was there, and 3 enables every key.
package gamemode

import (
	"context"
	"fmt"

	"github.com/karamble/logimarchy/hidpp"
)

// Feature is DisableKeysByUsage.
const Feature = hidpp.FeatureDisableKeysUsage

// Set lists the calls that change which keys are disabled, on top of the
// read-only ones.
var Set = hidpp.Allowlist{Feature: {0, 1, 2, 3}}

// perRequest is how many usages one request carries.
const perRequest = 16

// Capacity is how many keys the keyboard can disable at once.
func Capacity(ctx context.Context, dev *hidpp.Device) (int, error) {
	r, err := dev.Call(ctx, Feature, 0)
	if err != nil {
		return 0, err
	}
	if len(r) < 1 {
		return 0, fmt.Errorf("gamemode: short reply to the capacity")
	}
	return int(r[0]), nil
}

// Disable disables the keys with these HID usages, besides any disabled
// already.
func Disable(ctx context.Context, dev *hidpp.Device, usages []byte) error {
	return send(ctx, dev, 1, usages)
}

// Enable enables the keys with these HID usages again.
func Enable(ctx context.Context, dev *hidpp.Device, usages []byte) error {
	return send(ctx, dev, 2, usages)
}

// EnableAll enables every key.
func EnableAll(ctx context.Context, dev *hidpp.Device) error {
	_, err := dev.Call(ctx, Feature, 3)
	return err
}

// send passes usages sixteen at a time, a shorter list ended by a zero.
func send(ctx context.Context, dev *hidpp.Device, fn byte, usages []byte) error {
	for _, u := range usages {
		if u == 0 {
			return fmt.Errorf("gamemode: usage 0 ends a list and is no key")
		}
	}
	for len(usages) > 0 {
		n := min(perRequest, len(usages))
		packet := make([]byte, perRequest)
		copy(packet, usages[:n])
		if _, err := dev.Call(ctx, Feature, fn, packet...); err != nil {
			return err
		}
		usages = usages[n:]
	}
	return nil
}
