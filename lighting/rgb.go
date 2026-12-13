package lighting

import (
	"context"
	"fmt"

	"github.com/karamble/logimarchy/hidpp"
)

// Newer devices light their zones, which they call clusters, through
// feature 0x8071 instead of 0x8070. The ten parameter bytes are the same
// for the effects both have; what differs is how clusters and effects are
// listed, the call that sets one, and that the firmware shows a host's
// effect only once the host has taken the lighting over.
//
// None of the devices this program was developed on has 0x8071, so this is
// untested on hardware. The layouts follow Logitech's x8071 specification
// as logirgb's research notes transcribe it (MIT, copyright 2026 Maurits van
// der Schee), checked against OpenLogi's rgb_effects module (MIT OR
// Apache-2.0) and Solaar's settings, read for the facts.

// FeatureRGB is the RGB effects feature.
const FeatureRGB = hidpp.FeatureRGBEffects

// FeatureBrightness is the brightness control feature.
const FeatureBrightness = hidpp.FeatureBrightness

// SetRGB lists the calls that take the lighting over, hand it back and set
// a cluster's effect; SetBrightness the one that sets the brightness.
var (
	SetRGB        = hidpp.Allowlist{FeatureRGB: {1, 5}}
	SetBrightness = hidpp.Allowlist{FeatureBrightness: {2}}
)

// Effects only 0x8071 devices offer: colour cycling and the colour wave
// with a saturation, which the newest keyboards list instead of the plain
// ones.
const (
	EffectCycleS = 0x0015
	EffectWaveS  = 0x0016
)

// variants are the effect ids a zone may offer in place of one this
// package names.
var variants = map[uint16]uint16{EffectCycle: EffectCycleS, EffectWave: EffectWaveS}

// ZonesRGB reads every cluster of an 0x8071 device and the effects it
// offers. getInfo describes the device with FF FF 00, a cluster with n FF
// 00, and an effect with n e 00; each reply starts with the two indexes it
// is about.
func ZonesRGB(ctx context.Context, dev *hidpp.Device) ([]Zone, error) {
	info, err := dev.Call(ctx, FeatureRGB, 0, 0xFF, 0xFF, 0x00)
	if err != nil {
		return nil, err
	}
	if len(info) < 3 {
		return nil, fmt.Errorf("lighting: short reply to the device info")
	}
	var zones []Zone
	for c := 0; c < int(info[2]) && c < 16; c++ {
		ci, err := dev.Call(ctx, FeatureRGB, 0, byte(c), 0xFF, 0x00)
		if err != nil {
			return nil, err
		}
		if len(ci) < 5 {
			return nil, fmt.Errorf("lighting: short reply for cluster %d", c)
		}
		zone := Zone{Index: c, Location: int(ci[2])<<8 | int(ci[3]), Feature: FeatureRGB}
		for e := 0; e < int(ci[4]) && e < 32; e++ {
			ei, err := dev.Call(ctx, FeatureRGB, 0, byte(c), byte(e), 0x00)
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

// paramsRGB encodes the parameters of id. The plain effects have 0x8070's
// layout; the saturation variants carry a saturation at 1, full here, and
// a period stored big-endian one byte later than plain cycling's.
func (e Effect) paramsRGB(id uint16) ([10]byte, error) {
	switch id {
	case EffectCycleS:
		var b [10]byte
		p := periodOr(e.PeriodMs, 8000)
		b[1] = 0xFF
		b[6], b[7] = byte(p>>8), byte(p)
		b[8] = 100
		return b, nil
	case EffectWaveS:
		plain, err := e.Params()
		if err != nil {
			return plain, err
		}
		var b [10]byte
		p := periodOr(e.PeriodMs, 4000)
		b[1] = 0xFF
		b[6], b[7] = byte(p>>8), byte(p)
		b[8] = 100
		b[9] = plain[7]
		return b, nil
	}
	return e.Params()
}

// claimRGB takes the lighting over from the firmware: function 5 with set,
// the host owning the clusters and the power modes (3), and the
// no-activity events (4), as Solaar and G HUB send it. The onboard profiles
// are left in charge of everything else; this program never switches a
// device to host mode for its lighting, which would stop its buttons and
// DPI keys from working. While the host owns the power modes the firmware
// does not dim the lights on its own.
func claimRGB(ctx context.Context, dev *hidpp.Device) error {
	_, err := dev.Call(ctx, FeatureRGB, 5, 0x01, 0x03, 0x04)
	return err
}

// ReleaseRGB hands the lighting back to the firmware, which shows its own
// effect again and dims and sleeps as before.
func ReleaseRGB(ctx context.Context, dev *hidpp.Device) error {
	_, err := dev.Call(ctx, FeatureRGB, 5, 0x01, 0x00, 0x00)
	return err
}

// applyRGB sets cluster z to e: function 1 with the cluster, the effect's
// index in its list, the ten parameters, and 0x01, which keeps it in RAM
// in full power mode, as every reference sends it. Keeping an effect in a
// device's EEPROM this way is in the specification, but no reference does
// it, so this program does not either.
func applyRGB(ctx context.Context, dev *hidpp.Device, z Zone, idx int, id uint16, e Effect) error {
	p, err := e.paramsRGB(id)
	if err != nil {
		return err
	}
	if err := claimRGB(ctx, dev); err != nil {
		return fmt.Errorf("lighting: taking the lighting over: %w", err)
	}
	args := append([]byte{byte(z.Index), byte(idx)}, p[:]...)
	_, err = dev.Call(ctx, FeatureRGB, 1, append(args, 0x01)...)
	return err
}

// Brightness is what feature 0x8040 reports.
type Brightness struct {
	Min     int `json:"min"`
	Max     int `json:"max"`
	Current int `json:"current"`
}

// ReadBrightness reads the range, from getInfo (maximum at 0, minimum at 4,
// both big-endian), and the current value.
func ReadBrightness(ctx context.Context, dev *hidpp.Device) (Brightness, error) {
	info, err := dev.Call(ctx, FeatureBrightness, 0)
	if err != nil {
		return Brightness{}, err
	}
	if len(info) < 6 {
		return Brightness{}, fmt.Errorf("lighting: short reply to the brightness info")
	}
	b := Brightness{Max: int(info[0])<<8 | int(info[1]), Min: int(info[4])<<8 | int(info[5])}
	if b.Max <= b.Min {
		return Brightness{}, fmt.Errorf("lighting: a brightness range of %d to %d", b.Min, b.Max)
	}
	cur, err := dev.Call(ctx, FeatureBrightness, 1)
	if err != nil {
		return Brightness{}, err
	}
	if len(cur) < 2 {
		return Brightness{}, fmt.Errorf("lighting: short reply to the brightness")
	}
	b.Current = int(cur[0])<<8 | int(cur[1])
	return b, nil
}

// SetBrightnessTo sets the brightness, which must lie in the device's
// range: the device refuses a value outside it rather than clamping.
func SetBrightnessTo(ctx context.Context, dev *hidpp.Device, b Brightness, v int) error {
	if v < b.Min || v > b.Max {
		return fmt.Errorf("lighting: a brightness of %d is outside %d to %d", v, b.Min, b.Max)
	}
	_, err := dev.Call(ctx, FeatureBrightness, 2, byte(v>>8), byte(v))
	return err
}
