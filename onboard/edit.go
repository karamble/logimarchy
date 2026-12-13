package onboard

import (
	"fmt"
	"slices"
)

// Limits bound what an edit may set, as the device reports them: the DPI
// range and step from feature 0x2201 and the report intervals from 0x8060.
type Limits struct {
	MinDPI      int
	MaxDPI      int
	DPIStep     int
	IntervalsMs []int
	// Buttons is how many buttons the profile binds, from the description.
	Buttons int
}

// Edit names the fields of one profile to change. A nil field is left as it
// is, byte for byte.
type Edit struct {
	// DPI is the steps in order, one to five of them. Slots past the last
	// step are cleared, which the firmware reads as unused.
	DPI []int
	// DefaultDPI and ShiftDPI are slot numbers, counted from 0, into DPI.
	DefaultDPI *int
	ShiftDPI   *int
	// ReportIntervalMs is the polling interval: 1 ms is 1000 Hz.
	ReportIntervalMs *int
	// Buttons and GShift bind buttons, by slot counted from 0, to action ids
	// (see ParseAction), on the normal layer and the G-Shift layer.
	Buttons map[int]string
	GShift  map[int]string
	// LEDBlocks replaces the profile's LED blocks, by block index, with
	// eleven bytes each (see lighting.Effect.Block). The blocks are stored
	// in reverse zone order: on the G502 HERO block 0 drives the logo, zone
	// 1, and block 1 the DPI indicator, zone 0.
	LEDBlocks map[int][11]byte
}

// leftClick is the binding no edit may remove from the normal layer: a mouse
// that cannot click is one the user cannot use to put things right.
var leftClick = [4]byte{0x80, 0x01, 0x00, 0x01}

// Apply returns sector with the edit made and its checksum recomputed. Every
// byte the edit does not name is copied as it was, so anything this program
// does not decode survives. The sector passed in is not modified.
//
// The patching approach follows omalogi's src/onboard/edit.rs (MIT OR
// Apache-2.0, copyright 2026 elberacasa): copy what was read, change only
// what differs, seal.
func (e Edit) Apply(sector []byte, lim Limits) ([]byte, error) {
	if len(sector) < offLEDs {
		return nil, fmt.Errorf("onboard: a profile sector of %d bytes is too short", len(sector))
	}
	out := slices.Clone(sector)
	steps := 0
	if e.DPI != nil {
		if len(e.DPI) < 1 || len(e.DPI) > dpiSlots {
			return nil, fmt.Errorf("onboard: %d DPI steps, want 1 to %d", len(e.DPI), dpiSlots)
		}
		for i, v := range e.DPI {
			if err := lim.checkDPI(v); err != nil {
				return nil, fmt.Errorf("onboard: step %d: %w", i+1, err)
			}
		}
		for i := range dpiSlots {
			v := 0
			if i < len(e.DPI) {
				v = e.DPI[i]
			}
			out[offDPI+2*i] = byte(v)
			out[offDPI+2*i+1] = byte(v >> 8)
		}
		steps = len(e.DPI)
	} else {
		for i := range dpiSlots {
			if v := int(out[offDPI+2*i]) | int(out[offDPI+2*i+1])<<8; v != 0 && v != 0xFFFF {
				steps = i + 1
			}
		}
	}
	for _, f := range []struct {
		name string
		v    *int
		off  int
	}{
		{"default", e.DefaultDPI, offDefaultDPI},
		{"shift", e.ShiftDPI, offShiftDPI},
	} {
		if f.v == nil {
			// A slot left alone must still point at a step that exists.
			if int(out[f.off]) >= steps {
				out[f.off] = 0
			}
			continue
		}
		if *f.v < 0 || *f.v >= steps {
			return nil, fmt.Errorf("onboard: the %s DPI slot %d is not one of the %d steps", f.name, *f.v, steps)
		}
		out[f.off] = byte(*f.v)
	}
	for _, layer := range []struct {
		name string
		off  int
		set  map[int]string
	}{
		{"button", offButtons, e.Buttons},
		{"G-Shift button", offGShift, e.GShift},
	} {
		for slot, id := range layer.set {
			limit := buttonSlots
			if lim.Buttons > 0 {
				limit = lim.Buttons
			}
			if slot < 0 || slot >= limit {
				return nil, fmt.Errorf("onboard: there is no %s %d", layer.name, slot+1)
			}
			raw, err := ParseAction(id)
			if err != nil {
				return nil, err
			}
			at := layer.off + 4*slot
			var old [4]byte
			copy(old[:], out[at:at+4])
			// The same action stays byte for byte, padding and all.
			if sameAction(old, raw) {
				continue
			}
			copy(out[at:at+4], raw[:])
		}
	}
	for i, b := range e.LEDBlocks {
		if i < 0 || i > 1 {
			return nil, fmt.Errorf("onboard: there is no LED block %d", i)
		}
		copy(out[offLEDs+ledLen*i:offLEDs+ledLen*(i+1)], b[:])
	}
	if len(e.Buttons) > 0 {
		has := false
		for i := range buttonSlots {
			var b [4]byte
			copy(b[:], out[offButtons+4*i:offButtons+4*i+4])
			has = has || b == leftClick
		}
		if !has {
			return nil, fmt.Errorf("onboard: no button would be left click any more")
		}
	}
	if e.ReportIntervalMs != nil {
		if len(lim.IntervalsMs) > 0 && !slices.Contains(lim.IntervalsMs, *e.ReportIntervalMs) {
			return nil, fmt.Errorf("onboard: the device does not offer a %d ms report interval", *e.ReportIntervalMs)
		}
		if *e.ReportIntervalMs < 1 || *e.ReportIntervalMs > 0xFF {
			return nil, fmt.Errorf("onboard: a report interval of %d ms", *e.ReportIntervalMs)
		}
		out[offReportInterval] = byte(*e.ReportIntervalMs)
	}
	Seal(out)
	return out, nil
}

func (lim Limits) checkDPI(v int) error {
	if lim.MaxDPI > 0 && (v < lim.MinDPI || v > lim.MaxDPI) {
		return fmt.Errorf("%d DPI is outside %d to %d", v, lim.MinDPI, lim.MaxDPI)
	}
	if v <= 0 {
		return fmt.Errorf("%d DPI", v)
	}
	if lim.DPIStep > 0 && (v-lim.MinDPI)%lim.DPIStep != 0 {
		return fmt.Errorf("%d DPI is not a multiple of the %d step from %d", v, lim.DPIStep, lim.MinDPI)
	}
	return nil
}

// SetEnabled returns the directory sector with each named profile sector
// switched on or off, and its checksum recomputed. At least one profile must
// stay enabled.
func SetEnabled(dir []byte, enabled map[uint16]bool) ([]byte, error) {
	entries, err := ParseDirectory(dir)
	if err != nil {
		return nil, err
	}
	out := slices.Clone(dir)
	on := 0
	for i, e := range entries {
		state := e.Enabled
		if v, ok := enabled[e.Sector]; ok {
			state = v
		}
		if state {
			out[4*i+2] = 1
			on++
		} else {
			out[4*i+2] = 0
		}
	}
	for s := range enabled {
		found := false
		for _, e := range entries {
			found = found || e.Sector == s
		}
		if !found {
			return nil, fmt.Errorf("onboard: the directory names no profile in sector %04x", s)
		}
	}
	if on == 0 {
		return nil, fmt.Errorf("onboard: at least one profile must stay enabled")
	}
	Seal(out)
	return out, nil
}

// Seal writes the checksum of everything before the last two bytes into
// them.
func Seal(sector []byte) {
	crc := CRC(sector[:len(sector)-2])
	sector[len(sector)-2] = byte(crc >> 8)
	sector[len(sector)-1] = byte(crc)
}

// Changed lists the offsets where two sectors differ, for showing what a
// write will touch before it happens.
func Changed(a, b []byte) []int {
	var out []int
	for i := range min(len(a), len(b)) {
		if a[i] != b[i] {
			out = append(out, i)
		}
	}
	return out
}
