// Package lighting sets the colour LED effects of Logitech G devices,
// HID++ feature 0x8070.
//
// A device has zones, each offering a list of effects. Setting a zone takes
// the zone, the effect's index in that zone's list (not its id), ten bytes
// of parameters and a flag saying whether to keep it across a power cycle.
// On a mouse with onboard profiles the zone effect lasts only until the
// firmware next loads a profile, which re-applies the profile's own LED
// blocks; making it stick means writing those blocks.
//
// The parameter layouts are adapted from logirgb's lighting/effects.go
// (MIT, copyright 2026 Maurits van der Schee), which follows Solaar's
// LEDEffects table for its facts. The LED block layout is read off the
// profiles G HUB wrote on the development machine's G502 HERO.
package lighting

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/karamble/logimarchy/hidpp"
)

// Feature is the colour LED effects feature.
const Feature = hidpp.FeatureColorLEDEffects

// Set lists the call that changes a zone, on top of the read-only ones.
var Set = hidpp.Allowlist{Feature: {3}}

// Effect ids.
const (
	EffectOff     = 0x0000
	EffectStatic  = 0x0001
	EffectCycle   = 0x0003
	EffectWave    = 0x0004
	EffectBreathe = 0x000A
	// EffectStarlight is Logitech's starlight: two colours, which the G Pro
	// draws as a patch of the second gliding over the first.
	EffectStarlight = 0x0005
)

// EffectNames names the effects this package encodes.
var EffectNames = map[uint16]string{
	EffectOff: "off", EffectStatic: "static", EffectCycle: "cycle",
	EffectWave: "wave", EffectBreathe: "breathe", EffectStarlight: "starlight",
}

// WaveDirections are the directions a wave travels in, by the byte it
// sends. The G Pro draws these and refuses 4 and 5; 0 only cycles colours.
var WaveDirections = map[string]byte{
	"right": 1, "down": 2, "center-out": 3, "left": 6, "up": 7, "center-in": 8,
}

// Effect is what a zone should show.
type Effect struct {
	Name  string `json:"effect"`
	Color string `json:"color,omitempty"`
	// Color2 is starlight's second colour.
	Color2   string `json:"color2,omitempty"`
	PeriodMs int    `json:"periodMs,omitempty"`
	// Direction is the way a wave travels, one of WaveDirections; empty is
	// right.
	Direction string `json:"direction,omitempty"`
}

// ID returns the effect id for its name.
func (e Effect) ID() (uint16, bool) {
	for id, n := range EffectNames {
		if n == e.Name {
			return id, true
		}
	}
	return 0, false
}

// ParseColor reads #rrggbb or rrggbb.
func ParseColor(s string) ([3]byte, error) {
	s = strings.TrimPrefix(strings.TrimSpace(s), "#")
	if len(s) != 6 {
		return [3]byte{}, fmt.Errorf("lighting: %q is not a colour like #ff8800", s)
	}
	v, err := strconv.ParseUint(s, 16, 32)
	if err != nil {
		return [3]byte{}, fmt.Errorf("lighting: %q is not a colour like #ff8800", s)
	}
	return [3]byte{byte(v >> 16), byte(v >> 8), byte(v)}, nil
}

func periodOr(ms, def int) int {
	if ms <= 0 {
		return def
	}
	return max(500, min(60000, ms))
}

// Params encodes the ten parameter bytes of SetZoneEffect.
func (e Effect) Params() ([10]byte, error) {
	var b [10]byte
	id, ok := e.ID()
	if !ok {
		return b, fmt.Errorf("lighting: %q is not an effect this program sets", e.Name)
	}
	var rgb [3]byte
	if id == EffectStatic || id == EffectBreathe || id == EffectStarlight {
		var err error
		if rgb, err = ParseColor(e.Color); err != nil {
			return b, err
		}
	}
	switch id {
	case EffectStatic:
		copy(b[0:3], rgb[:])
		b[3] = 0x02
	case EffectBreathe:
		p := periodOr(e.PeriodMs, 4000)
		copy(b[0:3], rgb[:])
		b[3], b[4] = byte(p>>8), byte(p)
		// Intensity 0 reads as full; it is what G HUB stores.
		b[6] = 0
	case EffectCycle:
		p := periodOr(e.PeriodMs, 8000)
		b[5], b[6] = byte(p>>8), byte(p)
		b[7] = 100
	case EffectWave:
		// The period of one pass in milliseconds, its high byte last and
		// its low byte at 6, as Logitech's 0x8070 spec and logirgb have
		// it; then the direction and the intensity. Checked on the G Pro,
		// whose keys move with exactly these bytes. Solaar's layout for
		// this effect, the period at 6 and 7, is a guess it says no
		// device it has seen confirmed.
		p := periodOr(e.PeriodMs, 4000)
		b[9], b[6] = byte(p>>8), byte(p)
		b[7] = 1
		if e.Direction != "" {
			dir, ok := WaveDirections[e.Direction]
			if !ok {
				return b, fmt.Errorf("lighting: a wave does not travel %q", e.Direction)
			}
			b[7] = dir
		}
		b[8] = 100
	case EffectStarlight:
		// The base colour, then the second one, as logirgb and Solaar's
		// table from G HUB captures have them.
		second := e.Color2
		if second == "" {
			second = "#ffffff"
		}
		rgb2, err := ParseColor(second)
		if err != nil {
			return b, err
		}
		copy(b[0:3], rgb[:])
		copy(b[3:6], rgb2[:])
	}
	return b, nil
}

// Block encodes the eleven-byte LED block a profile stores for a zone: the
// effect id, then its parameters as G HUB writes them, which for a static
// colour leaves out the fixed-colour marker the live call carries.
func (e Effect) Block() ([11]byte, error) {
	var out [11]byte
	id, ok := e.ID()
	if !ok {
		return out, fmt.Errorf("lighting: %q is not an effect this program sets", e.Name)
	}
	p, err := e.Params()
	if err != nil {
		return out, err
	}
	out[0] = byte(id)
	copy(out[1:], p[:])
	if id == EffectStatic {
		out[4] = 0
	}
	return out, nil
}

// Zone is one zone and the effect ids it offers, in index order. Feature
// is the feature that lights it: 0x8070, or 0x8071 for a cluster of a
// newer device; zero means 0x8070.
type Zone struct {
	Index    int      `json:"zone"`
	Location int      `json:"location"`
	Effects  []uint16 `json:"effects"`
	Feature  uint16   `json:"feature,omitempty"`
}

// Has reports whether the zone offers the effect, and at which index.
func (z Zone) Has(id uint16) (int, bool) {
	idx, _, ok := z.find(id)
	return idx, ok
}

// find returns the index of the effect, or of the variant with a
// saturation that a newer device offers in its place, and which it is.
func (z Zone) find(id uint16) (int, uint16, bool) {
	for i, e := range z.Effects {
		if e == id {
			return i, e, true
		}
	}
	if v, ok := variants[id]; ok {
		for i, e := range z.Effects {
			if e == v {
				return i, e, true
			}
		}
	}
	return 0, 0, false
}

// Zones reads every zone and the effects it offers.
func Zones(ctx context.Context, dev *hidpp.Device) ([]Zone, error) {
	info, err := dev.Call(ctx, Feature, 0)
	if err != nil {
		return nil, err
	}
	if len(info) < 1 {
		return nil, fmt.Errorf("lighting: short reply to the zone count")
	}
	var zones []Zone
	for z := 0; z < int(info[0]) && z < 16; z++ {
		zi, err := dev.Call(ctx, Feature, 1, byte(z))
		if err != nil {
			return nil, err
		}
		if len(zi) < 4 {
			return nil, fmt.Errorf("lighting: short reply for zone %d", z)
		}
		zone := Zone{Index: z, Location: int(zi[1])<<8 | int(zi[2])}
		for e := 0; e < int(zi[3]) && e < 32; e++ {
			ei, err := dev.Call(ctx, Feature, 2, byte(z), byte(e))
			if err != nil {
				return nil, err
			}
			if len(ei) >= 4 {
				zone.Effects = append(zone.Effects, uint16(ei[2])<<8|uint16(ei[3]))
			}
		}
		zones = append(zones, zone)
	}
	return zones, nil
}

// Apply sets zone z to e. With persist the device keeps it across a power
// cycle, which only 0x8070 devices without onboard profiles do; a mouse
// keeps its lighting in its profiles instead.
func Apply(ctx context.Context, dev *hidpp.Device, z Zone, e Effect, persist bool) error {
	id, ok := e.ID()
	if !ok {
		return fmt.Errorf("lighting: %q is not an effect this program sets", e.Name)
	}
	idx, offered, ok := z.find(id)
	if !ok {
		return fmt.Errorf("lighting: zone %d has no %s effect", z.Index, e.Name)
	}
	if z.Feature == FeatureRGB {
		if persist {
			return fmt.Errorf("lighting: this device's lighting cannot be kept in its memory; it shows while the helper runs")
		}
		return applyRGB(ctx, dev, z, idx, offered, e)
	}
	p, err := e.Params()
	if err != nil {
		return err
	}
	args := append([]byte{byte(z.Index), byte(idx)}, p[:]...)
	flag := byte(0)
	if persist {
		flag = 1
	}
	_, err = dev.Call(ctx, Feature, 3, append(args, flag)...)
	return err
}

// Closest returns e if the zone offers it, or the nearest effect it does
// offer: a logo without wave shows cycle, and anything a zone cannot show
// becomes a static colour if it has one.
func Closest(z Zone, e Effect) Effect {
	if id, ok := e.ID(); ok {
		if _, ok := z.Has(id); ok {
			return e
		}
	}
	if e.Name == "wave" {
		if _, ok := z.Has(EffectCycle); ok {
			return Effect{Name: "cycle", PeriodMs: e.PeriodMs}
		}
	}
	// A zone without starlight, such as a logo, shows its base colour.
	if e.Color != "" {
		if _, ok := z.Has(EffectStatic); ok {
			return Effect{Name: "static", Color: e.Color}
		}
	}
	return Effect{Name: "off"}
}
