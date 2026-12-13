// Package onboard reads, and in later milestones writes, the profile memory
// of Logitech G devices through HID++ feature 0x8100.
//
// The memory is a set of sectors. Sector 0x0000 is the profile directory,
// 0x0001 onwards hold user profiles, and sectors from 0x0100 are the factory
// profiles in ROM, which are never written. Every sector ends in a
// CRC-16/CCITT-FALSE checksum, stored big-endian in its last two bytes; the
// firmware falls back to a ROM profile when a checksum does not match.
//
// The layout and the read sequence follow libratbag's src/hidpp20.c (MIT,
// copyright Red Hat and the libratbag contributors) and omalogi's
// src/onboard/format.rs (MIT OR Apache-2.0, copyright 2026 elberacasa).
package onboard

import (
	"context"
	"fmt"

	"github.com/karamble/logimarchy/hidpp"
)

// Feature is the onboard profiles feature.
const Feature = hidpp.FeatureOnboardProfiles

// Modes reported by function 2. In host mode the firmware ignores the stored
// profiles: buttons bound to DPI or profile actions do nothing, and no DPI
// or profile events are sent.
const (
	ModeOnboard = 1
	ModeHost    = 2
)

// ModeName names a mode for people.
func ModeName(m byte) string {
	switch m {
	case ModeOnboard:
		return "onboard"
	case ModeHost:
		return "host"
	}
	return fmt.Sprintf("mode %d", m)
}

// ROMBase is the first factory sector. Factory sectors carry no checksum.
const ROMBase = 0x0100

// Description is the reply of function 0: what the memory holds and how.
type Description struct {
	MemoryModel      byte `json:"memoryModel"`
	ProfileFormat    byte `json:"profileFormat"`
	MacroFormat      byte `json:"macroFormat"`
	ProfileCount     byte `json:"profileCount"`
	ROMProfileCount  byte `json:"romProfileCount"`
	ButtonCount      byte `json:"buttonCount"`
	SectorCount      byte `json:"sectorCount"`
	SectorSize       int  `json:"sectorSize"`
	MechanicalLayout byte `json:"mechanicalLayout"`
	VariousInfo      byte `json:"variousInfo"`
}

// Sector sizes accepted as plausible. The G502 family uses 255 and 256.
const (
	minSectorSize = 32
	maxSectorSize = 4096
)

// ParseDescription decodes function 0's reply.
func ParseDescription(b []byte) (Description, error) {
	if len(b) < 11 {
		return Description{}, fmt.Errorf("onboard: the description is %d bytes, want 11", len(b))
	}
	d := Description{
		MemoryModel:      b[0],
		ProfileFormat:    b[1],
		MacroFormat:      b[2],
		ProfileCount:     b[3],
		ROMProfileCount:  b[4],
		ButtonCount:      b[5],
		SectorCount:      b[6],
		SectorSize:       int(b[7])<<8 | int(b[8]),
		MechanicalLayout: b[9],
		VariousInfo:      b[10],
	}
	if d.SectorSize < minSectorSize || d.SectorSize > maxSectorSize {
		return Description{}, fmt.Errorf("onboard: a sector size of %d is not plausible", d.SectorSize)
	}
	return d, nil
}

// Layout names the profile format, which decides how a sector decodes.
func (d Description) Layout() string { return fmt.Sprintf("(%d,%d)", d.MemoryModel, d.ProfileFormat) }

// Sectors lists every sector worth reading for a full backup: the directory,
// each user sector, and the ROM directory and profiles.
func (d Description) Sectors() []uint16 {
	var s []uint16
	for i := 0; i < int(d.SectorCount); i++ {
		s = append(s, uint16(i))
	}
	for i := 0; i <= int(d.ROMProfileCount); i++ {
		s = append(s, ROMBase+uint16(i))
	}
	return s
}

// ReadDescription asks the device for its description.
func ReadDescription(ctx context.Context, dev *hidpp.Device) (Description, error) {
	out, err := dev.Call(ctx, Feature, 0)
	if err != nil {
		return Description{}, err
	}
	return ParseDescription(out)
}

// ReadMode returns ModeOnboard or ModeHost.
func ReadMode(ctx context.Context, dev *hidpp.Device) (byte, error) {
	out, err := dev.Call(ctx, Feature, 2)
	if err != nil {
		return 0, err
	}
	if len(out) < 1 {
		return 0, fmt.Errorf("onboard: short reply to the mode")
	}
	return out[0], nil
}

// ReadCurrentProfile returns the active profile, counted from 1. It is the
// second byte of the reply; libratbag's INDEX_OFFSET quirk is the same
// observation.
func ReadCurrentProfile(ctx context.Context, dev *hidpp.Device) (int, error) {
	out, err := dev.Call(ctx, Feature, 4)
	if err != nil {
		return 0, err
	}
	if len(out) < 2 {
		return 0, fmt.Errorf("onboard: short reply to the current profile")
	}
	return int(out[1]), nil
}

// ReadDPIIndex returns which of the active profile's DPI slots is in use,
// counted from 0.
func ReadDPIIndex(ctx context.Context, dev *hidpp.Device) (int, error) {
	out, err := dev.Call(ctx, Feature, 0x0B)
	if err != nil {
		return 0, err
	}
	if len(out) < 1 {
		return 0, fmt.Errorf("onboard: short reply to the DPI index")
	}
	return int(out[0]), nil
}

// ReadSector reads one whole sector, 16 bytes per request. The firmware
// refuses a read that would run past the end of the sector, so the last one
// starts at size-16 and overlaps the one before it.
func ReadSector(ctx context.Context, dev *hidpp.Device, sector uint16, size int) ([]byte, error) {
	if size < 16 {
		return nil, fmt.Errorf("onboard: a sector of %d bytes", size)
	}
	out := make([]byte, size)
	for off := 0; off < size; off += 16 {
		at := min(off, size-16)
		chunk, err := dev.Call(ctx, Feature, 5, byte(sector>>8), byte(sector), byte(at>>8), byte(at))
		if err != nil {
			return nil, fmt.Errorf("onboard: sector %04x at %d: %w", sector, at, err)
		}
		if len(chunk) < 16 {
			return nil, fmt.Errorf("onboard: sector %04x at %d: short reply", sector, at)
		}
		copy(out[at:at+16], chunk[:16])
	}
	return out, nil
}

// CRC is CRC-16/CCITT-FALSE: initial value 0xFFFF, polynomial 0x1021.
func CRC(b []byte) uint16 {
	crc := uint16(0xFFFF)
	for _, c := range b {
		crc ^= uint16(c) << 8
		for range 8 {
			if crc&0x8000 != 0 {
				crc = crc<<1 ^ 0x1021
			} else {
				crc <<= 1
			}
		}
	}
	return crc
}

// Valid reports whether a sector ends in the checksum of the bytes before it.
func Valid(sector []byte) bool {
	if len(sector) < 3 {
		return false
	}
	n := len(sector)
	return CRC(sector[:n-2]) == uint16(sector[n-2])<<8|uint16(sector[n-1])
}

// Blank reports whether a sector was never written: every byte 0xFF.
func Blank(sector []byte) bool {
	for _, b := range sector {
		if b != 0xFF {
			return false
		}
	}
	return len(sector) > 0
}

// Empty reports whether a sector holds only zeros.
func Empty(sector []byte) bool {
	for _, b := range sector {
		if b != 0 {
			return false
		}
	}
	return len(sector) > 0
}

// DirectoryEntry is one profile named by a directory sector.
type DirectoryEntry struct {
	Sector  uint16 `json:"sector"`
	Enabled bool   `json:"enabled"`
}

// ParseDirectory decodes the user directory, sector 0x0000: four bytes per
// entry, the sector big-endian, an enabled flag and a reserved byte, ended by
// 0xFFFF. Its checksum must match.
func ParseDirectory(sector []byte) ([]DirectoryEntry, error) {
	if !Valid(sector) {
		return nil, fmt.Errorf("onboard: the directory's checksum does not match")
	}
	return parseEntries(sector)
}

// ParseROMDirectory decodes the factory directory at ROMBase, which has the
// same entries and no checksum.
func ParseROMDirectory(sector []byte) ([]DirectoryEntry, error) {
	return parseEntries(sector)
}

func parseEntries(sector []byte) ([]DirectoryEntry, error) {
	var entries []DirectoryEntry
	for i := 0; i+4 <= len(sector)-2; i += 4 {
		s := uint16(sector[i])<<8 | uint16(sector[i+1])
		if s == 0xFFFF {
			return entries, nil
		}
		entries = append(entries, DirectoryEntry{Sector: s, Enabled: sector[i+2] != 0})
	}
	return nil, fmt.Errorf("onboard: the directory has no end marker")
}
