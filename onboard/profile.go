package onboard

import (
	"context"
	"fmt"
	"slices"
	"unicode/utf16"

	"github.com/karamble/logimarchy/hidpp"
)

// Profile layout offsets, shared by the profile formats of memory model 1
// that libratbag reads with one layout (src/hidpp20.c, union
// hidpp20_internal_profile).
const (
	offReportInterval = 0
	offDefaultDPI     = 1
	offShiftDPI       = 2
	offDPI            = 3
	dpiSlots          = 5
	offButtons        = 32
	offGShift         = 96
	buttonSlots       = 16
	offName           = 160
	nameLen           = 48
	offLEDs           = 208
	ledLen            = 11
)

// DecodableLayouts are the (memory model, profile format) pairs this package
// reads. Others are refused rather than guessed at.
var DecodableLayouts = [][2]byte{{1, 1}, {1, 2}, {1, 3}, {1, 4}, {1, 5}}

// Decodable reports whether d's profiles can be read.
func (d Description) Decodable() bool {
	return slices.Contains(DecodableLayouts, [2]byte{d.MemoryModel, d.ProfileFormat})
}

// Profile is what one profile sector holds, decoded as far as the panel and
// the daemon need. The sector's own bytes stay authoritative: an edit patches
// them, it never rebuilds a sector from this.
type Profile struct {
	Sector           uint16 `json:"sector"`
	Enabled          bool   `json:"enabled"`
	ReportIntervalMs int    `json:"reportIntervalMs"`
	// DPI holds the five slots in order; 0 marks a slot that is not used.
	DPI           []int     `json:"dpi"`
	DefaultDPI    int       `json:"defaultDpiIndex"`
	ShiftDPI      int       `json:"shiftDpiIndex"`
	Name          string    `json:"name,omitempty"`
	Buttons       []Binding `json:"buttons"`
	GShift        []Binding `json:"gshift"`
	ChecksumValid bool      `json:"checksumValid"`
}

// Steps returns the DPI slots in use, in order, with their slot numbers.
func (p Profile) Steps() (slots []int, values []int) {
	for i, v := range p.DPI {
		if v > 0 {
			slots = append(slots, i)
			values = append(values, v)
		}
	}
	return slots, values
}

// ParseProfile decodes a profile sector of a decodable layout.
func ParseProfile(sector []byte, buttons int) (Profile, error) {
	if len(sector) < offLEDs {
		return Profile{}, fmt.Errorf("onboard: a profile sector of %d bytes is too short", len(sector))
	}
	p := Profile{
		ReportIntervalMs: int(sector[offReportInterval]),
		DefaultDPI:       int(sector[offDefaultDPI]),
		ShiftDPI:         int(sector[offShiftDPI]),
		DPI:              make([]int, dpiSlots),
		ChecksumValid:    Valid(sector),
	}
	for i := range dpiSlots {
		v := int(sector[offDPI+2*i]) | int(sector[offDPI+2*i+1])<<8
		if v == 0xFFFF {
			v = 0
		}
		p.DPI[i] = v
	}
	if buttons <= 0 || buttons > buttonSlots {
		buttons = buttonSlots
	}
	for i := range buttons {
		p.Buttons = append(p.Buttons, ParseBinding(sector[offButtons+4*i:offButtons+4*i+4]))
		p.GShift = append(p.GShift, ParseBinding(sector[offGShift+4*i:offGShift+4*i+4]))
	}
	p.Name = parseName(sector[offName : offName+nameLen])
	return p, nil
}

// parseName reads a UTF-16LE name, ended by 0x0000 or unwritten 0xFFFF.
func parseName(b []byte) string {
	var units []uint16
	for i := 0; i+1 < len(b); i += 2 {
		u := uint16(b[i]) | uint16(b[i+1])<<8
		if u == 0 || u == 0xFFFF {
			break
		}
		units = append(units, u)
	}
	return string(utf16.Decode(units))
}

// ReadProfiles reads the directory and every profile it names. A directory
// that was never written yields no profiles and no error.
func ReadProfiles(ctx context.Context, dev *hidpp.Device, desc Description) ([]Profile, error) {
	if !desc.Decodable() {
		return nil, fmt.Errorf("onboard: layout %s is not one this program reads", desc.Layout())
	}
	dir, err := ReadSector(ctx, dev, 0, desc.SectorSize)
	if err != nil {
		return nil, err
	}
	if Blank(dir) {
		return nil, nil
	}
	entries, err := ParseDirectory(dir)
	if err != nil {
		return nil, err
	}
	var out []Profile
	for _, e := range entries {
		if e.Sector >= ROMBase || e.Sector == 0 {
			continue
		}
		data, err := ReadSector(ctx, dev, e.Sector, desc.SectorSize)
		if err != nil {
			return nil, err
		}
		p, err := ParseProfile(data, int(desc.ButtonCount))
		if err != nil {
			return nil, err
		}
		p.Sector, p.Enabled = e.Sector, e.Enabled
		out = append(out, p)
	}
	return out, nil
}

// Control lists the calls that change what the device does right now
// without writing its memory: the mode, the active profile and the active
// DPI slot.
var Control = hidpp.Allowlist{Feature: {1, 3, 0x0C}}

// SetMode switches between ModeOnboard and ModeHost. Host mode does not
// survive a power cycle.
func SetMode(ctx context.Context, dev *hidpp.Device, mode byte) error {
	if mode != ModeOnboard && mode != ModeHost {
		return fmt.Errorf("onboard: mode %d is neither onboard nor host", mode)
	}
	_, err := dev.Call(ctx, Feature, 1, mode)
	return err
}

// SelectProfile makes profile n, counted from 1, the active one. It only
// works in onboard mode, and only for an enabled profile.
func SelectProfile(ctx context.Context, dev *hidpp.Device, n int) error {
	if n < 1 || n > 0xFF {
		return fmt.Errorf("onboard: there is no profile %d", n)
	}
	_, err := dev.Call(ctx, Feature, 3, 0, byte(n))
	return err
}

// SelectDPIIndex makes slot i of the active profile the DPI in use.
func SelectDPIIndex(ctx context.Context, dev *hidpp.Device, i int) error {
	if i < 0 || i >= dpiSlots {
		return fmt.Errorf("onboard: there is no DPI slot %d", i)
	}
	_, err := dev.Call(ctx, Feature, 0x0C, byte(i))
	return err
}

// Event is a notification from the onboard profiles feature.
type Event struct {
	// ProfileSector is set when the active profile changed.
	ProfileSector uint16
	// DPIIndex is set, from 0, when the active DPI slot changed; -1 otherwise.
	DPIIndex int
}

// ParseEvent decodes notification function fn with params: function 0 when
// the profile changed, carrying its sector, and function 1 when the DPI slot
// changed, carrying its index. Both arrive only in onboard mode.
func ParseEvent(fn byte, params []byte) (Event, bool) {
	switch fn {
	case 0:
		if len(params) < 2 {
			return Event{}, false
		}
		return Event{ProfileSector: uint16(params[0])<<8 | uint16(params[1]), DPIIndex: -1}, true
	case 1:
		if len(params) < 1 {
			return Event{}, false
		}
		return Event{DPIIndex: int(params[0])}, true
	}
	return Event{}, false
}
