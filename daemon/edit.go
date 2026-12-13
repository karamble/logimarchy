package daemon

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/karamble/logimarchy/backup"
	"github.com/karamble/logimarchy/hidpp"
	"github.com/karamble/logimarchy/onboard"
	"github.com/karamble/logimarchy/probe"
	"github.com/karamble/logimarchy/proto"
)

// verifiedLayouts are the devices whose onboard memory this program has
// written, read back and restored on real hardware with the self-test, by
// USB id and layout. Others need the user's acceptance for each write.
// docs/hardware-tests.md records each run.
var verifiedLayouts = map[string]string{
	// G502 SE HERO, firmware U1 27.03.B0010.
	"046d:c08b": "(1,2)",
}

// editArgs are the arguments of mouse.profile.edit.
type editArgs struct {
	Device  string `json:"device"`
	Profile int    `json:"profile"`
	// DPI is the steps in order; nil leaves them.
	DPI          []int `json:"dpi"`
	DefaultIndex *int  `json:"defaultIndex"`
	ShiftIndex   *int  `json:"shiftIndex"`
	RateMs       *int  `json:"rateMs"`
	// Only switches every other profile off, so the profile button cannot
	// leave this one.
	Only bool `json:"only"`
	// Activate makes the edited profile the active one.
	Activate bool `json:"activate"`
	// Enabled turns the profile on or off in the directory. The firmware
	// only lets the host select a profile that is on, and the profile
	// button only cycles through those.
	Enabled *bool `json:"enabled"`
	// Accept takes responsibility for writing a layout not yet verified.
	Accept bool `json:"accept"`
	// Buttons and GShift bind buttons, numbered from 1 as they are printed,
	// to action ids.
	Buttons map[string]string `json:"buttons"`
	GShift  map[string]string `json:"gshift"`
	// LEDBlocks replaces the profile's LED blocks; only the daemon's own
	// lighting save sets it.
	LEDBlocks map[int][11]byte `json:"-"`
}

// slots turns button numbers counted from 1 into slots counted from 0.
func slots(in map[string]string) (map[int]string, error) {
	if len(in) == 0 {
		return nil, nil
	}
	out := map[int]string{}
	for k, v := range in {
		n, err := strconv.Atoi(k)
		if err != nil || n < 1 {
			return nil, &proto.Error{Kind: proto.KindInvalid, Message: fmt.Sprintf("%q is not a button number", k)}
		}
		out[n-1] = v
	}
	return out, nil
}

// EditResult says what an edit wrote and where the backup taken before it is.
type EditResult struct {
	Backup  string   `json:"backup"`
	Written []string `json:"written"`
	Reload  string   `json:"reload,omitempty"`
}

// limits reads what the device accepts from its probe.
func limits(p probe.Device) onboard.Limits {
	var lim onboard.Limits
	if p.DPI != nil && len(p.DPI.Ranges) > 0 {
		r := p.DPI.Ranges[0]
		lim.MinDPI, lim.MaxDPI, lim.DPIStep = r.Min, r.Max, r.Step
	}
	if p.ReportRate != nil {
		lim.IntervalsMs = p.ReportRate.SupportedMs
	}
	if p.Onboard != nil {
		lim.Buttons = int(p.Onboard.Description.ButtonCount)
	}
	return lim
}

// takeBackup saves the whole onboard memory before a write.
func (d *Daemon) takeBackup(ctx context.Context, dev *hidpp.Device, p probe.Device, reason string) (string, error) {
	if d.opts.Store == nil {
		return "", errors.New("no config directory to keep a backup in, so nothing is written")
	}
	who := backup.Device{ID: p.Node.USBID, Name: p.Name}
	if p.Info != nil {
		who.UnitID, who.Firmware = p.Info.UnitID, p.Info.Firmware
	}
	b, err := backup.Take(ctx, dev, who, reason, time.Now())
	if err != nil {
		return "", err
	}
	return b.Save(d.opts.Store)
}

// editProfile edits one profile in the device's memory: check, back up,
// write and verify the profile, make the firmware load it if it is active,
// then the directory when other profiles are switched off. Each write reads
// back and undoes itself on a mismatch.
func (d *Daemon) editProfile(ctx context.Context, dev *hidpp.Device, p probe.Device, a editArgs) (EditResult, error) {
	var res EditResult
	if err := d.othersBlock(); err != nil {
		return res, err
	}
	if err := d.gate(ctx, dev, p, a.Accept); err != nil {
		return res, err
	}
	desc, err := onboard.ReadDescription(ctx, dev)
	if err != nil {
		return res, err
	}
	if a.Profile < 1 || a.Profile > int(desc.ProfileCount) {
		return res, &proto.Error{Kind: proto.KindInvalid, Message: fmt.Sprintf("there is no profile %d", a.Profile)}
	}
	sector := uint16(a.Profile)
	dir, err := onboard.ReadSector(ctx, dev, 0, desc.SectorSize)
	if err != nil {
		return res, err
	}
	entries, err := onboard.ParseDirectory(dir)
	if err != nil {
		return res, err
	}
	cur, err := onboard.ReadSector(ctx, dev, sector, desc.SectorSize)
	if err != nil {
		return res, err
	}
	buttons, err := slots(a.Buttons)
	if err != nil {
		return res, err
	}
	gshift, err := slots(a.GShift)
	if err != nil {
		return res, err
	}
	// Keys are named by the characters they type; the profile stores
	// positions.
	layout := d.macros.Layout()
	if buttons, err = storedKeys(buttons, layout); err != nil {
		return res, err
	}
	if gshift, err = storedKeys(gshift, layout); err != nil {
		return res, err
	}
	next, err := onboard.Edit{DPI: a.DPI, DefaultDPI: a.DefaultIndex, ShiftDPI: a.ShiftIndex, ReportIntervalMs: a.RateMs, Buttons: buttons, GShift: gshift, LEDBlocks: a.LEDBlocks}.Apply(cur, limits(p))
	if err != nil {
		return res, &proto.Error{Kind: proto.KindInvalid, Message: err.Error()}
	}
	var newDir []byte
	if a.Enabled != nil && !*a.Enabled {
		if a.Only || a.Activate {
			return res, &proto.Error{Kind: proto.KindInvalid, Message: "a profile cannot be switched off and made active at once"}
		}
		active, err := onboard.ReadCurrentProfile(ctx, dev)
		if err != nil {
			return res, err
		}
		if active == a.Profile {
			return res, &proto.Error{Kind: proto.KindInvalid, Message: "the active profile cannot be switched off; switch to another one first"}
		}
	}
	if a.Only || a.Activate || a.Enabled != nil {
		want := map[uint16]bool{sector: a.Enabled == nil || *a.Enabled}
		if a.Only {
			for _, e := range entries {
				if e.Sector != sector && e.Sector < onboard.ROMBase {
					want[e.Sector] = false
				}
			}
		}
		if newDir, err = onboard.SetEnabled(dir, want); err != nil {
			return res, &proto.Error{Kind: proto.KindInvalid, Message: err.Error()}
		}
	}

	if res.Backup, err = d.takeBackup(ctx, dev, p, "before-edit"); err != nil {
		return res, fmt.Errorf("taking the backup failed, so nothing was written: %w", err)
	}

	written, err := onboard.Commit(ctx, dev, []onboard.Change{{Sector: sector, Old: cur, New: next}})
	if err != nil {
		return res, err
	}
	for _, s := range written {
		res.Written = append(res.Written, fmt.Sprintf("%04x", s))
	}

	// The firmware reads a profile when it switches to it, so a rewritten
	// active profile has to be selected again to take effect. On the G502
	// HERO the self-test found that selecting the active profile again is
	// enough, which also works when it is the only enabled profile.
	active, err := onboard.ReadCurrentProfile(ctx, dev)
	if err != nil {
		return res, err
	}
	if len(written) > 0 && active == a.Profile {
		res.Reload = onboard.ReloadReselect
		if err := onboard.SelectProfile(ctx, dev, a.Profile); err != nil {
			return res, fmt.Errorf("the profile is written but loading it failed: %w", err)
		}
	}

	if newDir != nil {
		dirWritten, err := onboard.Commit(ctx, dev, []onboard.Change{{Sector: 0, Old: dir, New: newDir}})
		if err != nil {
			return res, fmt.Errorf("the profile is written but the directory is not: %w", err)
		}
		if len(dirWritten) > 0 {
			res.Written = append(res.Written, "0000")
		}
	}
	switch {
	case a.Activate || a.Only:
		// Changing the directory can move the firmware's idea of the active
		// profile, so it is selected again whatever it says.
		if err := onboard.SelectProfile(ctx, dev, a.Profile); err != nil {
			return res, fmt.Errorf("the memory is written but selecting profile %d failed: %w", a.Profile, err)
		}
		active = a.Profile
	case newDir != nil:
		// Turning another profile on or off leaves the active one active.
		if err := onboard.SelectProfile(ctx, dev, active); err != nil {
			return res, fmt.Errorf("the directory is written but selecting profile %d again failed: %w", active, err)
		}
	}
	// Selecting the profile that is already active reloads its values but
	// keeps the DPI slot it was on, which on the G502 HERO left an edited
	// profile on its first step. An edited active profile starts on its
	// default step, as it does after a switch, and so does a profile asked
	// to be made active, even when its memory already held the edit.
	if active == a.Profile && (len(res.Written) > 0 || a.Activate) {
		if err := onboard.SelectDPIIndex(ctx, dev, int(next[1])); err != nil {
			return res, fmt.Errorf("the memory is written but moving to the default DPI step failed: %w", err)
		}
	}
	return res, nil
}

// selfTest backs up, then runs the self-test on a spare profile.
func (d *Daemon) selfTest(ctx context.Context, dev *hidpp.Device, p probe.Device) (map[string]any, error) {
	if err := d.othersBlock(); err != nil {
		return nil, err
	}
	if p.Onboard == nil {
		return nil, &proto.Error{Kind: proto.KindUnsupported, Message: "this device has no onboard profiles"}
	}
	path, err := d.takeBackup(ctx, dev, p, "before-selftest")
	if err != nil {
		return nil, fmt.Errorf("taking the backup failed, so the self-test did not run: %w", err)
	}
	r, err := onboard.SelfTest(ctx, dev, limits(p))
	if err != nil {
		return nil, err
	}
	// A self-test that passed on this very mouse is as good as accepting
	// its layout.
	if r.Passed {
		d.recordConsent(p.Node.USBID, p.Onboard.Layout, true)
	}
	return map[string]any{"backup": path, "report": r, "device": p.Node.USBID, "layout": p.Onboard.Layout}, nil
}
