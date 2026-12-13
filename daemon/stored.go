package daemon

import (
	"context"
	"fmt"
	"time"

	"github.com/karamble/logimarchy/hidpp"
	"github.com/karamble/logimarchy/macro"
	"github.com/karamble/logimarchy/onboard"
	"github.com/karamble/logimarchy/probe"
	"github.com/karamble/logimarchy/proto"
)

// A macro stored in the mouse plays with nothing running here: the mouse
// types it itself, on any computer. It is compiled for the keyboard layout
// of this desktop, so it types the same characters on a computer set to the
// same layout. Each takes a spare sector of the mouse's memory, and a
// button of a profile is bound to it.

// storeArgs are the arguments of mouse.macro.store.
type storeArgs struct {
	Device string `json:"device"`
	// Macro is a macro's id or name.
	Macro string `json:"macro"`
	// Profile is the profile's sector; 0 is the active one.
	Profile int `json:"profile"`
	// Button is counted from 1, as the panel prints it.
	Button int  `json:"button"`
	GShift bool `json:"gshift"`
	Accept bool `json:"accept"`
}

// StoreResult says where a macro went.
type StoreResult struct {
	Backup  string   `json:"backup"`
	Written []string `json:"written"`
	Sector  string   `json:"sector"`
	// Bytes is how much of the sector the macro takes, of Room.
	Bytes int `json:"bytes"`
	Room  int `json:"room"`
}

// storedSteps turns a macro's actions into the steps a mouse stores.
func storedSteps(acts []macro.Action) ([]onboard.MacroStep, error) {
	var out []onboard.MacroStep
	for _, a := range acts {
		if a.Wait > 0 {
			ms := int((a.Wait + time.Millisecond - 1) / time.Millisecond)
			out = append(out, onboard.MacroStep{Kind: "wait", WaitMs: ms})
			continue
		}
		usage, mod, ok := macro.HIDKey(a.Code)
		if !ok {
			return nil, fmt.Errorf("it presses a key a mouse cannot send, such as a media key; it can only be played from here")
		}
		kind := "up"
		if a.Down {
			kind = "down"
		}
		out = append(out, onboard.MacroStep{Kind: kind, Modifiers: mod, Usage: usage})
	}
	return out, nil
}

// describeMacro writes a stored macro in the step syntax, as l types it.
func describeMacro(steps []onboard.MacroStep, l *macro.Layout) string {
	var acts []macro.Action
	for _, s := range steps {
		if s.Kind == "wait" {
			if s.WaitMs > 0 {
				acts = append(acts, macro.Action{Wait: time.Duration(s.WaitMs) * time.Millisecond})
			}
			continue
		}
		down := s.Kind == "down"
		for bit := range 8 {
			if s.Modifiers&(1<<bit) != 0 {
				code, _ := macro.ModifierCode(1 << bit)
				acts = append(acts, macro.Action{Code: code, Down: down})
			}
		}
		if s.Usage != 0 {
			code, ok := macro.KeyCode(s.Usage)
			if !ok {
				return fmt.Sprintf("%d steps", len(steps))
			}
			acts = append(acts, macro.Action{Code: code, Down: down})
		}
	}
	return macro.Format(acts, l)
}

// storeMacro compiles a macro and stores it in the mouse, bound to a
// button: check, back up, write the macro's sector, then the profile, each
// read back, and make the firmware load the profile again if it is active.
func (d *Daemon) storeMacro(ctx context.Context, dev *hidpp.Device, p probe.Device, a storeArgs) (StoreResult, error) {
	var res StoreResult
	invalidf := func(format string, args ...any) error {
		return &proto.Error{Kind: proto.KindInvalid, Message: fmt.Sprintf(format, args...)}
	}
	if err := d.othersBlock(); err != nil {
		return res, err
	}
	if err := d.gate(ctx, dev, p, a.Accept); err != nil {
		return res, err
	}
	var m *macro.Macro
	for _, c := range d.macros.Config().Macros {
		if c.ID == a.Macro || (m == nil && c.Name == a.Macro) {
			m = &c
		}
	}
	if m == nil {
		return res, invalidf("there is no macro %q", a.Macro)
	}
	layout := d.macros.Layout()
	acts, err := macro.Parse(m.Steps, layout)
	if err != nil {
		return res, invalidf("%s: %v", m.Name, err)
	}
	steps, err := storedSteps(acts)
	if err != nil {
		return res, invalidf("%s cannot be stored in the mouse: %v", m.Name, err)
	}
	program, err := onboard.EncodeMacro(steps)
	if err != nil {
		return res, invalidf("%v", err)
	}

	desc, err := onboard.ReadDescription(ctx, dev)
	if err != nil {
		return res, err
	}
	res.Bytes, res.Room = len(program), onboard.MacroRoom(desc.SectorSize)
	if res.Bytes > res.Room {
		return res, invalidf("%s takes %d bytes of the mouse's memory, and a stored macro has %d; a shorter one fits", m.Name, res.Bytes, res.Room)
	}
	active, err := onboard.ReadCurrentProfile(ctx, dev)
	if err != nil {
		return res, err
	}
	if a.Profile == 0 {
		a.Profile = active
	}
	if a.Profile < 1 || a.Profile > int(desc.ProfileCount) {
		return res, invalidf("there is no profile %d", a.Profile)
	}
	lim := limits(p)
	if a.Button < 1 || a.Button > lim.Buttons {
		return res, invalidf("there is no button %d", a.Button)
	}
	dir, err := onboard.ReadSector(ctx, dev, 0, desc.SectorSize)
	if err != nil {
		return res, err
	}
	entries, err := onboard.ParseDirectory(dir)
	if err != nil {
		return res, err
	}
	sectors := map[uint16][]byte{}
	var profiles []onboard.Profile
	named := false
	for s := uint16(1); s < uint16(desc.SectorCount) && s < onboard.ROMBase; s++ {
		data, err := onboard.ReadSector(ctx, dev, s, desc.SectorSize)
		if err != nil {
			return res, err
		}
		sectors[s] = data
	}
	for _, e := range entries {
		data, ok := sectors[e.Sector]
		if !ok {
			continue
		}
		prof, err := onboard.ParseProfile(data, int(desc.ButtonCount))
		if err != nil {
			return res, fmt.Errorf("profile %d does not decode: %w", e.Sector, err)
		}
		prof.Sector, prof.Enabled = e.Sector, e.Enabled
		profiles = append(profiles, prof)
		named = named || int(e.Sector) == a.Profile
	}
	if !named {
		return res, invalidf("the mouse's directory names no profile %d", a.Profile)
	}
	profSector := uint16(a.Profile)
	var current onboard.Binding
	for _, prof := range profiles {
		if prof.Sector == profSector {
			layer := prof.Buttons
			if a.GShift {
				layer = prof.GShift
			}
			if a.Button-1 < len(layer) {
				current = layer[a.Button-1]
			}
		}
	}
	keep, _, _ := current.MacroAt()
	free := onboard.MacroSectors(desc, entries, profiles, sectors, keep)
	if len(free) == 0 {
		return res, invalidf("the mouse has no spare sector left for another macro; bind a button that plays one to something else, and its sector is free again")
	}
	target := free[0]
	macroData, err := onboard.MacroSector(program, desc.SectorSize)
	if err != nil {
		return res, invalidf("%v", err)
	}
	profData, err := onboard.BindMacro(sectors[profSector], a.GShift, a.Button-1, target, lim)
	if err != nil {
		return res, invalidf("%v", err)
	}
	res.Sector = fmt.Sprintf("%04x", target)

	step, err := onboard.ReadDPIIndex(ctx, dev)
	if err != nil {
		return res, err
	}
	if res.Backup, err = d.takeBackup(ctx, dev, p, "before-macro"); err != nil {
		return res, fmt.Errorf("taking the backup failed, so nothing was written: %w", err)
	}
	// The macro first: a button is never bound to a sector that does not
	// hold its program yet.
	written, err := onboard.Commit(ctx, dev, []onboard.Change{
		{Sector: target, Old: sectors[target], New: macroData},
		{Sector: profSector, Old: sectors[profSector], New: profData},
	})
	if err != nil {
		return res, err
	}
	res.Written = []string{}
	for _, s := range written {
		res.Written = append(res.Written, fmt.Sprintf("%04x", s))
	}
	// The firmware reads a profile and its macros when it switches to it.
	// Selecting the active profile again reloads it, and leaves it on its
	// first DPI step, so the step it was on is selected again too.
	if len(written) > 0 && active == a.Profile {
		if err := onboard.SelectProfile(ctx, dev, a.Profile); err != nil {
			return res, fmt.Errorf("the macro is stored but loading the profile again failed: %w", err)
		}
		if err := onboard.SelectDPIIndex(ctx, dev, step); err != nil {
			return res, fmt.Errorf("the macro is stored but going back to DPI step %d failed: %w", step+1, err)
		}
	}
	return res, nil
}
