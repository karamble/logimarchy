// Package perkey sets the colour of each key on Logitech G keyboards, HID++
// feature 0x8080.
//
// Keys come in types, a bit each: 0x01 the keyboard keys, whose ids are
// their HID usages, 0x10 the logo, 0x40 the indicators. A colour frame
// carries a type, a count and up to fourteen (key, red, green, blue)
// entries in one 64-byte report; nothing shows until the frame buffer is
// flushed. Per-key colours live in the keyboard's RAM only and are gone
// after a power cycle, so they are set again whenever the keyboard
// appears.
//
// The facts come from OpenRGB's LogitechHIDPP20Controller and g810-led,
// which were read, not copied (both GPL); the code is this program's own.
package perkey

import (
	"context"
	"fmt"
	"sort"

	"github.com/karamble/logimarchy/hidpp"
)

// Feature is the per-key lighting feature.
const Feature = hidpp.FeaturePerKeyLighting

// Read lists the calls that read the key list; Set the ones that change
// colours and show them.
var (
	Read = hidpp.Allowlist{Feature: {0, 1, 2}}
	Set  = hidpp.Allowlist{Feature: {3, 5}}
)

// Key types.
const (
	TypeKeys       uint16 = 0x0001
	TypeLogo       uint16 = 0x0010
	TypeIndicators uint16 = 0x0040
)

// keysPerFrame is how many entries fit one 64-byte report after the
// four-byte header.
const keysPerFrame = 14

// Key names one light: its type and its id within the type.
type Key struct {
	Type uint16 `json:"type"`
	ID   byte   `json:"id"`
}

// Info is what the keyboard has. The key list is what the keyboard's
// controller can light, which on the G Pro includes keys its case does not
// have, both the ANSI and the ISO ones among them.
type Info struct {
	Types uint16 `json:"types"`
	Keys  []Key  `json:"keys"`
	// V2 marks a keyboard lit through 0x8081, whose keys are zones.
	V2 bool `json:"v2,omitempty"`
}

// Has reports whether the keyboard has key k.
func (in Info) Has(k Key) bool {
	for _, x := range in.Keys {
		if x == k {
			return true
		}
	}
	return false
}

// ReadInfo reads the key types the keyboard offers and every key of the
// ones this package handles, by reading their colours back.
func ReadInfo(ctx context.Context, dev *hidpp.Device) (Info, error) {
	out, err := dev.Call(ctx, Feature, 0)
	if err != nil {
		return Info{}, err
	}
	if len(out) < 2 {
		return Info{}, fmt.Errorf("perkey: short reply to the info")
	}
	in := Info{Types: uint16(out[0])<<8 | uint16(out[1])}
	for _, t := range []uint16{TypeKeys, TypeLogo, TypeIndicators} {
		if in.Types&t == 0 {
			continue
		}
		ids, err := readType(ctx, dev, t)
		if err != nil {
			return in, fmt.Errorf("perkey: key type %#x: %w", t, err)
		}
		for _, id := range ids {
			in.Keys = append(in.Keys, Key{Type: t, ID: id})
		}
	}
	return in, nil
}

// readType asks how many keys a type has, then pages through its colour
// readback, fourteen keys a page, for their ids. The count bounds the
// pages: past it the G Pro answers empty pages and then repeats earlier
// ids, and the info's own key count reads 2 on it, so neither can be the
// bound.
func readType(ctx context.Context, dev *hidpp.Device, t uint16) ([]byte, error) {
	c, err := dev.Call(ctx, Feature, 1, byte(t>>8), byte(t))
	if err != nil {
		return nil, err
	}
	if len(c) < 2 {
		return nil, fmt.Errorf("perkey: short reply to the key count")
	}
	count := min(int(c[0])<<8|int(c[1]), 256)
	seen := map[byte]bool{}
	var ids []byte
	for start := 0; start < count && len(ids) < count; start += keysPerFrame {
		out, err := dev.Call(ctx, Feature, 2, byte(t>>8), byte(t), byte(start>>8), byte(start), 0)
		if err != nil {
			return nil, err
		}
		found := 0
		for e := 4; e+4 <= len(out) && len(ids) < count; e += 4 {
			if out[e] == 0 || seen[out[e]] {
				continue
			}
			seen[out[e]] = true
			ids = append(ids, out[e])
			found++
		}
		if found == 0 {
			break
		}
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids, nil
}

// Color is a key's colour.
type Color [3]byte

// Apply sets every key in colors and flushes, so they show at once. Keys
// the keyboard does not have are skipped. Each frame waits for the
// keyboard's acknowledgement before the next goes out, which is the pacing
// the keyboard needs: unpaced frames get dropped.
func Apply(ctx context.Context, dev *hidpp.Device, in Info, colors map[Key]Color) error {
	if in.V2 {
		return applyV2(ctx, dev, in, colors)
	}
	byType := map[uint16][]Key{}
	for k := range colors {
		if in.Has(k) {
			byType[k.Type] = append(byType[k.Type], k)
		}
	}
	types := make([]uint16, 0, len(byType))
	for t := range byType {
		types = append(types, t)
	}
	sort.Slice(types, func(i, j int) bool { return types[i] < types[j] })
	for _, t := range types {
		keys := byType[t]
		sort.Slice(keys, func(i, j int) bool { return keys[i].ID < keys[j].ID })
		for off := 0; off < len(keys); off += keysPerFrame {
			chunk := keys[off:min(off+keysPerFrame, len(keys))]
			p := []byte{byte(t >> 8), byte(t), 0, byte(len(chunk))}
			for _, k := range chunk {
				c := colors[k]
				p = append(p, k.ID, c[0], c[1], c[2])
			}
			if _, err := dev.Call(ctx, Feature, 3, p...); err != nil {
				return fmt.Errorf("perkey: setting key type %#x: %w", t, err)
			}
		}
	}
	if _, err := dev.Call(ctx, Feature, 5); err != nil {
		return fmt.Errorf("perkey: showing the colours: %w", err)
	}
	return nil
}
