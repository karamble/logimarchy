package onboard

import (
	"context"
	"fmt"
	"slices"

	"github.com/karamble/logimarchy/hidpp"
)

// A stored macro is a program the mouse plays by itself when a button bound
// to it is pressed, with no host program running. The program sits in a
// user sector of its own, ends with an end mark and is sealed with the
// sector's checksum like any other; the button's binding names the sector
// and the offset the program starts at.
//
// The op codes and their encoding follow libratbag's src/hidpp20.h (union
// hidpp20_macro_data, MIT) and were confirmed on a G502 SE HERO: a key
// press is 0x43 with a modifier byte and a HID keyboard usage, its release
// 0x44 with the same two, a pause 0x40 with milliseconds, big-endian, and
// the end 0xFF. A modifier goes down and up on its own, as its bit with no
// usage, as libratbag reads it, and the firmware holds it for the keys
// pressed until it comes up (docs/hardware-tests.md).
const (
	macroNoop    = 0x00
	macroDelay   = 0x40
	macroKeyDown = 0x43
	macroKeyUp   = 0x44
	macroEnd     = 0xFF
)

// MacroStep is one step of a stored macro.
type MacroStep struct {
	// Kind is "down", "up" or "wait".
	Kind string `json:"kind"`
	// Modifiers holds the modifier bits, left Ctrl first, as a button's key
	// binding does; Usage is the HID keyboard usage, 0 for a modifier on
	// its own.
	Modifiers byte `json:"modifiers,omitempty"`
	Usage     byte `json:"usage,omitempty"`
	// WaitMs is the pause of a wait step.
	WaitMs int `json:"waitMs,omitempty"`
}

// maxDelay is the longest pause one delay op holds.
const maxDelay = 0xFFFF

// EncodeMacro compiles steps into a program, end mark included.
func EncodeMacro(steps []MacroStep) ([]byte, error) {
	var out []byte
	for i, s := range steps {
		switch s.Kind {
		case "down", "up":
			if s.Modifiers == 0 && s.Usage == 0 {
				return nil, fmt.Errorf("onboard: macro step %d presses no key", i+1)
			}
			op := byte(macroKeyDown)
			if s.Kind == "up" {
				op = macroKeyUp
			}
			out = append(out, op, s.Modifiers, s.Usage)
		case "wait":
			if s.WaitMs < 0 {
				return nil, fmt.Errorf("onboard: macro step %d waits %d ms", i+1, s.WaitMs)
			}
			for left := s.WaitMs; left > 0; left -= maxDelay {
				ms := min(left, maxDelay)
				out = append(out, macroDelay, byte(ms>>8), byte(ms))
			}
		default:
			return nil, fmt.Errorf("onboard: macro step %d is a %q, not down, up or wait", i+1, s.Kind)
		}
	}
	return append(out, macroEnd), nil
}

// DecodeMacro reads the program that starts at the beginning of b, up to
// its end mark. An op this program does not know, or a program that runs
// off the end of b, is an error, so a sector that decodes is one that holds
// a macro this program could have written.
func DecodeMacro(b []byte) ([]MacroStep, error) {
	var out []MacroStep
	for i := 0; i < len(b); {
		switch op := b[i]; op {
		case macroEnd:
			return out, nil
		case macroNoop:
			i++
		case macroDelay, macroKeyDown, macroKeyUp:
			if i+3 > len(b) {
				return nil, fmt.Errorf("onboard: the macro breaks off at byte %d", i)
			}
			switch op {
			case macroDelay:
				out = append(out, MacroStep{Kind: "wait", WaitMs: int(b[i+1])<<8 | int(b[i+2])})
			case macroKeyDown:
				out = append(out, MacroStep{Kind: "down", Modifiers: b[i+1], Usage: b[i+2]})
			default:
				out = append(out, MacroStep{Kind: "up", Modifiers: b[i+1], Usage: b[i+2]})
			}
			i += 3
		default:
			return nil, fmt.Errorf("onboard: the macro has op %#02x at byte %d, which this program does not write", op, i)
		}
	}
	return nil, fmt.Errorf("onboard: the macro has no end")
}

// MacroSector lays a program out as a whole sector: the program first, the
// rest zero, the checksum last.
func MacroSector(program []byte, size int) ([]byte, error) {
	if room := size - 2; len(program) > room {
		return nil, fmt.Errorf("onboard: the macro takes %d bytes, and one sector holds %d", len(program), room)
	}
	out := make([]byte, size)
	copy(out, program)
	Seal(out)
	return out, nil
}

// MacroRoom is how many bytes of program a sector of size holds.
func MacroRoom(size int) int { return size - 2 }

// MacroBinding is the binding that plays the program at the start of
// sector. A binding names its sector in one byte.
func MacroBinding(sector uint16) ([4]byte, error) {
	if sector == 0 || sector > 0xFF {
		return [4]byte{}, fmt.Errorf("onboard: a macro cannot live in sector %04x", sector)
	}
	return [4]byte{0x00, byte(sector), 0x00, 0x00}, nil
}

// MacroAt says which sector and offset a macro binding plays.
func (b Binding) MacroAt() (sector uint16, offset int, ok bool) {
	if b.Kind != "macro" {
		return 0, 0, false
	}
	return uint16(b.Raw[1]), int(b.Raw[3]), true
}

// MacroSectors lists the user sectors a stored macro may take, from the
// memory as read: every sector that is not the directory, not a profile the
// directory names, not past the user sectors, and either never written or
// holding a macro no button of any profile plays any more. keep is a
// sector one binding is about to stop playing, which may be reused too.
// sectors maps each user sector to its bytes; profiles are the profiles
// the directory names, with their bindings.
func MacroSectors(desc Description, entries []DirectoryEntry, profiles []Profile, sectors map[uint16][]byte, keep uint16) []uint16 {
	taken := map[uint16]bool{0: true}
	for _, e := range entries {
		taken[e.Sector] = true
	}
	// A sector the directory does not name but which is in the profile
	// range is left alone too: it may hold a profile switched out of the
	// directory by another program.
	for s := uint16(1); s <= uint16(desc.ProfileCount); s++ {
		taken[s] = true
	}
	played := map[uint16]int{}
	for _, p := range profiles {
		for _, b := range slices.Concat(p.Buttons, p.GShift) {
			if s, _, ok := b.MacroAt(); ok {
				played[s]++
			}
		}
	}
	var out []uint16
	for s := uint16(1); s < uint16(desc.SectorCount) && s < ROMBase && s <= 0xFF; s++ {
		data, ok := sectors[s]
		if taken[s] || !ok {
			continue
		}
		free := Blank(data) || Empty(data)
		if !free && Valid(data) {
			if _, err := DecodeMacro(data[:len(data)-2]); err == nil {
				free = played[s] == 0 || (s == keep && played[s] == 1)
			}
		}
		if free {
			out = append(out, s)
		}
	}
	// The sector the binding already plays comes first, so storing a macro
	// on a button again rewrites it in place.
	if i := slices.Index(out, keep); i > 0 {
		out = append([]uint16{keep}, slices.Delete(out, i, i+1)...)
	}
	return out
}

// ReadMacros reads the program every macro binding of profiles plays and
// keeps it on the binding. A binding whose sector does not read, does not
// check out or holds no program this package decodes is left without one,
// and says so.
func ReadMacros(ctx context.Context, dev *hidpp.Device, desc Description, profiles []Profile) error {
	read := map[uint16][]byte{}
	for pi := range profiles {
		for _, layer := range [][]Binding{profiles[pi].Buttons, profiles[pi].GShift} {
			for bi := range layer {
				s, off, ok := layer[bi].MacroAt()
				if !ok {
					continue
				}
				data, seen := read[s]
				if !seen {
					if s == 0 || s >= uint16(desc.SectorCount) || s >= ROMBase {
						data = nil
					} else {
						var err error
						if data, err = ReadSector(ctx, dev, s, desc.SectorSize); err != nil {
							return err
						}
						if !Valid(data) {
							data = nil
						}
					}
					read[s] = data
				}
				if data == nil || off >= len(data)-2 {
					layer[bi].Text = "stored macro, unreadable"
					continue
				}
				steps, err := DecodeMacro(data[off : len(data)-2])
				if err != nil {
					layer[bi].Text = "stored macro, not one this program reads"
					continue
				}
				layer[bi].Macro = steps
			}
		}
	}
	return nil
}

// BindMacro returns a profile sector with one button, on the normal layer
// or the G-Shift one, bound to the program at the start of macroSector,
// and its checksum recomputed. The last left click is never given up.
func BindMacro(sector []byte, gshift bool, slot int, macroSector uint16, lim Limits) ([]byte, error) {
	if len(sector) < offLEDs {
		return nil, fmt.Errorf("onboard: a profile sector of %d bytes is too short", len(sector))
	}
	limit := buttonSlots
	if lim.Buttons > 0 {
		limit = lim.Buttons
	}
	if slot < 0 || slot >= limit {
		return nil, fmt.Errorf("onboard: there is no button %d", slot+1)
	}
	raw, err := MacroBinding(macroSector)
	if err != nil {
		return nil, err
	}
	out := slices.Clone(sector)
	base := offButtons
	if gshift {
		base = offGShift
	}
	copy(out[base+4*slot:base+4*slot+4], raw[:])
	if !gshift {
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
	Seal(out)
	return out, nil
}
