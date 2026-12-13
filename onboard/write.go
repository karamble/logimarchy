package onboard

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/karamble/logimarchy/hidpp"
)

// Write lists the calls that change the device's memory: start a write,
// send sixteen bytes, end the write. Only the writer below sends them, and
// only for user sectors.
var Write = hidpp.Allowlist{Feature: {6, 7, 8}}

// ErrROM refuses a write to a factory sector.
var ErrROM = errors.New("onboard: factory sectors are never written")

// writeSector sends one whole sector: function 6 names the sector and its
// length, function 7 carries sixteen bytes at a time, and function 8 ends
// the write. The sequence follows libratbag's src/hidpp20.c (MIT).
//
// Some firmware answers the end of a write with a hardware error and keeps
// the bytes all the same (omalogi's G502 X notes), so that answer is not
// taken as a failure here; the read-back that follows decides.
func writeSector(ctx context.Context, dev *hidpp.Device, sector uint16, data []byte) error {
	if sector >= ROMBase {
		return ErrROM
	}
	size := len(data)
	if _, err := dev.Call(ctx, Feature, 6, byte(sector>>8), byte(sector), 0, 0, byte(size>>8), byte(size)); err != nil {
		return fmt.Errorf("onboard: starting the write of sector %04x: %w", sector, err)
	}
	for off := 0; off < size; off += 16 {
		chunk := bytes.Repeat([]byte{0xFF}, 16)
		copy(chunk, data[off:min(off+16, size)])
		if _, err := dev.Call(ctx, Feature, 7, chunk...); err != nil {
			return fmt.Errorf("onboard: writing sector %04x at %d: %w", sector, off, err)
		}
	}
	if _, err := dev.Call(ctx, Feature, 8); err != nil {
		if e, ok := errors.AsType[*hidpp.Error](err); ok && e.Code == hidpp.ErrCodeHardware {
			return nil
		}
		return fmt.Errorf("onboard: ending the write of sector %04x: %w", sector, err)
	}
	return nil
}

// WriteError says a write did not land as intended, and whether the sector
// was put back.
type WriteError struct {
	Sector   uint16
	Err      error
	Restored bool
}

func (e *WriteError) Error() string {
	state := "and putting the old bytes back failed too"
	if e.Restored {
		state = "and the old bytes are back"
	}
	return fmt.Sprintf("onboard: writing sector %04x failed (%v), %s", e.Sector, e.Err, state)
}

func (e *WriteError) Unwrap() error { return e.Err }

// WriteVerified writes data to sector when it differs from old, which must
// be what the sector holds now, reads it back, and on any failure or
// mismatch writes old back and checks that too. It reports whether anything
// was written.
func WriteVerified(ctx context.Context, dev *hidpp.Device, sector uint16, old, data []byte) (bool, error) {
	if len(old) != len(data) {
		return false, fmt.Errorf("onboard: sector %04x: %d bytes to replace %d", sector, len(data), len(old))
	}
	if bytes.Equal(old, data) {
		return false, nil
	}
	if sector >= ROMBase {
		return false, ErrROM
	}
	err := writeSector(ctx, dev, sector, data)
	if err == nil {
		var back []byte
		back, err = ReadSector(ctx, dev, sector, len(data))
		if err == nil && !bytes.Equal(back, data) {
			err = fmt.Errorf("the sector read back differs at %d bytes", len(Changed(back, data)))
		}
		if err == nil {
			return true, nil
		}
	}
	werr := &WriteError{Sector: sector, Err: err}
	if rerr := writeSector(ctx, dev, sector, old); rerr == nil {
		if back, rerr := ReadSector(ctx, dev, sector, len(old)); rerr == nil && bytes.Equal(back, old) {
			werr.Restored = true
		}
	}
	return true, werr
}

// Change is one sector to replace.
type Change struct {
	Sector uint16
	Old    []byte
	New    []byte
}

// Commit writes changes in order, each verified. When one fails, the ones
// already written are put back in reverse order, so a failed commit leaves
// the memory as it was. It returns the sectors that were written.
func Commit(ctx context.Context, dev *hidpp.Device, changes []Change) ([]uint16, error) {
	var done []Change
	for _, c := range changes {
		wrote, err := WriteVerified(ctx, dev, c.Sector, c.Old, c.New)
		if err != nil {
			for _, d := range slices.Backward(done) {
				if _, uerr := WriteVerified(ctx, dev, d.Sector, d.New, d.Old); uerr != nil {
					return nil, fmt.Errorf("%w; undoing sector %04x failed as well: %v", err, d.Sector, uerr)
				}
			}
			return nil, err
		}
		if wrote {
			done = append(done, c)
		}
	}
	var sectors []uint16
	for _, c := range done {
		sectors = append(sectors, c.Sector)
	}
	return sectors, nil
}
