package perkey

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/karamble/logimarchy/hidpp"
)

// Newer keyboards set key colours through feature 0x8081 instead of 0x8080.
// Keys are zones numbered 1 to 254 rather than typed ids: a key's zone is
// its HID usage less 3, a modifier's its usage less 0x78, and the logo is
// 210. The keyboard lists the zones it has as a bitmap, 112 zones a page,
// and has no colour readback. A report sets one colour on up to thirteen
// zones, and nothing shows until the frame is ended.
//
// None of the devices this program was developed on has 0x8081, so this is
// untested on hardware. The layouts follow Logitech's x8081 specification
// as logirgb's research notes transcribe it (MIT, copyright 2026 Maurits van
// der Schee), checked against OpenLogi's per_key_lighting module (MIT OR
// Apache-2.0) and Solaar's key table, read for the facts.

// FeatureV2 is the newer per-key lighting feature.
const FeatureV2 = hidpp.FeaturePerKeyLightingV2

// SetV2 lists the calls that colour zones and end the frame.
var SetV2 = hidpp.Allowlist{FeatureV2: {6, 7}}

const (
	zonesPerPage  = 112
	zonesPerColor = 13
	logoZone      = 210
)

// ReadInfoV2 reads the zones the keyboard has and keeps those this program
// draws: the keyboard keys, the modifiers and the logo.
func ReadInfoV2(ctx context.Context, dev *hidpp.Device) (Info, error) {
	in := Info{V2: true}
	for page := range 3 {
		out, err := dev.Call(ctx, FeatureV2, 0, 0x00, byte(page))
		if err != nil {
			if page > 0 {
				// A keyboard with fewer zones may refuse the later pages.
				break
			}
			return Info{}, err
		}
		if len(out) < 16 {
			return Info{}, fmt.Errorf("perkey: short reply to zone page %d", page)
		}
		for i, b := range out[2:16] {
			for bit := range 8 {
				if b&(1<<bit) == 0 {
					continue
				}
				if k, ok := keyOfZone(page*zonesPerPage + i*8 + bit); ok {
					in.Keys = append(in.Keys, k)
					in.Types |= k.Type
				}
			}
		}
	}
	return in, nil
}

// keyOfZone names the key a zone lights, if it is one this program draws.
func keyOfZone(z int) (Key, bool) {
	switch {
	case z >= 1 && z <= 0x65-3:
		return Key{TypeKeys, byte(z + 3)}, true
	case z >= 104 && z <= 111:
		return Key{TypeKeys, byte(z + 0x78)}, true
	case z == logoZone:
		return Key{TypeLogo, 1}, true
	}
	return Key{}, false
}

// zoneOf is the inverse of keyOfZone.
func zoneOf(k Key) (byte, bool) {
	switch {
	case k.Type == TypeKeys && k.ID >= 0x04 && k.ID <= 0x65:
		return k.ID - 3, true
	case k.Type == TypeKeys && k.ID >= 0xE0 && k.ID <= 0xE7:
		return k.ID - 0x78, true
	case k.Type == TypeLogo && k.ID == 1:
		return logoZone, true
	}
	return 0, false
}

// busyRetries is how often a report the keyboard answers busy is sent
// again, 30 ms further apart each time: a G515 is busy for a moment after
// its first frame, as OpenLogi and Solaar found.
const busyRetries = 3

func callV2(ctx context.Context, dev *hidpp.Device, fn byte, p ...byte) error {
	for try := 0; ; try++ {
		_, err := dev.Call(ctx, FeatureV2, fn, p...)
		e, busy := errors.AsType[*hidpp.Error](err)
		if err == nil || !busy || e.Code != hidpp.ErrCodeBusy || try == busyRetries {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Duration(try+1) * 30 * time.Millisecond):
		}
	}
}

// applyV2 sets the keys in colors, one report per colour for up to thirteen
// keys, and ends the frame so they show. Every key the keyboard has should
// be in colors: once per-key colours take over, a key left out shows white.
func applyV2(ctx context.Context, dev *hidpp.Device, in Info, colors map[Key]Color) error {
	byColor := map[Color][]byte{}
	for k, c := range colors {
		if z, ok := zoneOf(k); ok && in.Has(k) {
			byColor[c] = append(byColor[c], z)
		}
	}
	order := make([]Color, 0, len(byColor))
	for c := range byColor {
		order = append(order, c)
	}
	slices.SortFunc(order, func(a, b Color) int { return slices.Compare(a[:], b[:]) })
	for _, c := range order {
		zones := byColor[c]
		slices.Sort(zones)
		for off := 0; off < len(zones); off += zonesPerColor {
			chunk := zones[off:min(off+zonesPerColor, len(zones))]
			// Zone 0 pads the report; it lights nothing.
			p := make([]byte, 3+zonesPerColor)
			copy(p, c[:])
			copy(p[3:], chunk)
			if err := callV2(ctx, dev, 6, p...); err != nil {
				return fmt.Errorf("perkey: setting zones to %02x%02x%02x: %w", c[0], c[1], c[2], err)
			}
		}
	}
	// The end of the frame: not persisted, no frame counting, as every
	// reference sends it.
	if err := callV2(ctx, dev, 7, 0, 0, 0, 0, 0); err != nil {
		return fmt.Errorf("perkey: showing the colours: %w", err)
	}
	return nil
}
