package onboard

import (
	"bytes"
	"context"
	"fmt"

	"github.com/karamble/logimarchy/hidpp"
)

// CheckItem is one thing the check looked at.
type CheckItem struct {
	Name   string `json:"name"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail,omitempty"`
}

// CheckReport says whether the memory reads the way this program expects,
// which is what an edit relies on.
type CheckReport struct {
	Layout string      `json:"layout"`
	Passed bool        `json:"passed"`
	Items  []CheckItem `json:"items"`
}

func (r *CheckReport) add(name string, ok bool, detail string, args ...any) {
	r.Items = append(r.Items, CheckItem{Name: name, OK: ok, Detail: fmt.Sprintf(detail, args...)})
	if !ok {
		r.Passed = false
	}
}

// Check reads the memory, writes nothing, and reports whether it can be
// edited safely: the layout is one this program decodes, the directory and
// every enabled profile read the same twice and carry valid checksums, an
// edit that changes nothing reproduces every byte, and in onboard mode the
// sensor runs at the DPI the active profile names.
func Check(ctx context.Context, dev *hidpp.Device) (CheckReport, error) {
	desc, err := ReadDescription(ctx, dev)
	if err != nil {
		return CheckReport{}, err
	}
	r := CheckReport{Layout: desc.Layout(), Passed: true}
	r.add("layout", desc.Decodable(), "memory model %d, profile format %d", desc.MemoryModel, desc.ProfileFormat)
	if !desc.Decodable() {
		return r, nil
	}

	twice := func(sector uint16) ([]byte, bool, error) {
		a, err := ReadSector(ctx, dev, sector, desc.SectorSize)
		if err != nil {
			return nil, false, err
		}
		b, err := ReadSector(ctx, dev, sector, desc.SectorSize)
		if err != nil {
			return nil, false, err
		}
		return a, bytes.Equal(a, b), nil
	}

	dir, same, err := twice(0)
	if err != nil {
		return r, err
	}
	r.add("directory reads the same twice", same, "")
	if Blank(dir) {
		r.add("directory written", false, "the profile directory was never written; the profiles have to be set up first")
		return r, nil
	}
	entries, err := ParseDirectory(dir)
	r.add("directory checksum", err == nil, "%v", errText(err))
	if err != nil {
		return r, nil
	}

	var profiles []Profile
	for _, e := range entries {
		if e.Sector == 0 || e.Sector >= ROMBase || e.Sector > uint16(desc.ProfileCount) {
			r.add(fmt.Sprintf("profile in sector %04x", e.Sector), false, "the directory names a sector outside the user profiles")
			continue
		}
		data, same, err := twice(e.Sector)
		if err != nil {
			return r, err
		}
		name := fmt.Sprintf("profile %d", e.Sector)
		r.add(name+" reads the same twice", same, "")
		r.add(name+" checksum", Valid(data), "")
		p, err := ParseProfile(data, int(desc.ButtonCount))
		r.add(name+" decodes", err == nil, "%v", errText(err))
		if err == nil {
			p.Sector, p.Enabled = e.Sector, e.Enabled
			profiles = append(profiles, p)
		}
		round, err := Edit{}.Apply(data, Limits{})
		r.add(name+" survives an empty edit", err == nil && bytes.Equal(round, data), "")
	}

	mode, err := ReadMode(ctx, dev)
	if err != nil {
		return r, err
	}
	if mode == ModeOnboard {
		active, err := ReadCurrentProfile(ctx, dev)
		if err != nil {
			return r, err
		}
		slot, err := ReadDPIIndex(ctx, dev)
		if err != nil {
			return r, err
		}
		cur, err := dev.Call(ctx, hidpp.FeatureAdjustableDPI, 2, 0)
		if err == nil && len(cur) >= 3 {
			live := int(cur[1])<<8 | int(cur[2])
			for _, p := range profiles {
				if int(p.Sector) == active && slot < len(p.DPI) {
					r.add("live DPI matches the active profile", live == p.DPI[slot],
						"the sensor runs at %d, profile %d slot %d holds %d", live, active, slot, p.DPI[slot])
				}
			}
		}
	}
	return r, nil
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
