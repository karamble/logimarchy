package daemon

import (
	"context"
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/karamble/logimarchy/backup"
	"github.com/karamble/logimarchy/hidpp"
	"github.com/karamble/logimarchy/onboard"
	"github.com/karamble/logimarchy/probe"
	"github.com/karamble/logimarchy/proto"
)

// Every write to a mouse's memory is preceded by a backup of all of it.
// Restoring one puts it back: only the user sectors that differ are
// written, each read back, all of them undone if one does not match, and a
// backup of the memory as it was before the restore is taken first, so a
// restore can be undone too. Undo restores the newest backup taken before
// a write, which takes back the last change.

// BackupView is one backup as the panel lists it.
type BackupView struct {
	Name    string `json:"name"`
	Created string `json:"created"`
	Reason  string `json:"reason"`
}

// RestoreResult says what a restore wrote.
type RestoreResult struct {
	Restored string   `json:"restored"`
	Backup   string   `json:"backup"`
	Written  []string `json:"written"`
	// Skipped are sectors the backup holds damaged, which are never
	// written back.
	Skipped []string `json:"skipped,omitempty"`
}

func unitOf(p probe.Device) string {
	if p.Info != nil {
		return p.Info.UnitID
	}
	return ""
}

// backups lists a device's backups, newest first.
func (d *Daemon) backups(p probe.Device) ([]BackupView, error) {
	if d.opts.Store == nil {
		return nil, fmt.Errorf("no config directory, so no backups")
	}
	names, err := d.opts.Store.List(backup.Dir(p.Node.USBID, unitOf(p)))
	if err != nil {
		return nil, err
	}
	out := []BackupView{}
	for _, n := range slices.Backward(names) {
		if !strings.HasSuffix(n, ".json") {
			continue
		}
		stamp, reason, _ := strings.Cut(strings.TrimSuffix(n, ".json"), "-")
		out = append(out, BackupView{Name: n, Created: stamp, Reason: reason})
	}
	return out, nil
}

// restore puts one of the device's backups back.
func (d *Daemon) restore(ctx context.Context, dev *hidpp.Device, p probe.Device, name string, accept bool) (RestoreResult, error) {
	var res RestoreResult
	if name == "" || strings.ContainsAny(name, "/\\") || name != path.Base(name) {
		return res, &proto.Error{Kind: proto.KindInvalid, Message: fmt.Sprintf("%q is not a backup's name", name)}
	}
	if err := d.othersBlock(); err != nil {
		return res, err
	}
	if err := d.gate(ctx, dev, p, accept); err != nil {
		return res, err
	}
	data, err := d.opts.Store.Read(path.Join(backup.Dir(p.Node.USBID, unitOf(p)), name), 0o600)
	if err != nil {
		return res, &proto.Error{Kind: proto.KindInvalid, Message: fmt.Sprintf("no backup %q of this device: %v", name, err)}
	}
	b, err := backup.Parse(data)
	if err != nil {
		return res, err
	}
	// The backup has to be of this very device, its memory laid out the
	// same way.
	if b.Device.ID != p.Node.USBID || b.Device.UnitID != unitOf(p) {
		return res, &proto.Error{Kind: proto.KindInvalid, Message: fmt.Sprintf("backup %q is of %s %s, not of this device", name, b.Device.ID, b.Device.UnitID)}
	}
	desc, err := onboard.ReadDescription(ctx, dev)
	if err != nil {
		return res, err
	}
	if desc.SectorSize != b.Description.SectorSize || desc.ProfileCount != b.Description.ProfileCount {
		return res, &proto.Error{Kind: proto.KindInvalid, Message: "the device's memory is laid out differently from the backup's"}
	}
	changes, skipped, err := b.Plan(func(s uint16) ([]byte, error) { return onboard.ReadSector(ctx, dev, s, desc.SectorSize) })
	if err != nil {
		return res, err
	}
	res.Restored, res.Skipped, res.Written = name, skipped, []string{}
	if len(changes) == 0 {
		return res, nil
	}
	if res.Backup, err = d.takeBackup(ctx, dev, p, "before-restore"); err != nil {
		return res, fmt.Errorf("taking the backup failed, so nothing was written: %w", err)
	}
	written, err := onboard.Commit(ctx, dev, changes)
	if err != nil {
		return res, err
	}
	for _, s := range written {
		res.Written = append(res.Written, fmt.Sprintf("%04x", s))
	}
	// The firmware reads a profile when it switches to it: the profile the
	// backup had active is selected, if it is on, and its DPI step with it.
	target := b.CurrentProfile
	if dir, err := onboard.ReadSector(ctx, dev, 0, desc.SectorSize); err == nil {
		if entries, err := onboard.ParseDirectory(dir); err == nil {
			on := false
			for _, e := range entries {
				on = on || (int(e.Sector) == target && e.Enabled)
			}
			if !on {
				target, _ = onboard.ReadCurrentProfile(ctx, dev)
			}
		}
	}
	if target > 0 {
		if err := onboard.SelectProfile(ctx, dev, target); err != nil {
			return res, fmt.Errorf("the backup is back but loading profile %d failed: %w", target, err)
		}
		if target == b.CurrentProfile {
			onboard.SelectDPIIndex(ctx, dev, b.DPIIndex)
		}
	}
	return res, nil
}

// undo restores the newest backup taken before a write.
func (d *Daemon) undo(ctx context.Context, dev *hidpp.Device, p probe.Device, accept bool) (RestoreResult, error) {
	list, err := d.backups(p)
	if err != nil {
		return RestoreResult{}, err
	}
	for _, b := range list {
		if strings.HasPrefix(b.Reason, "before-") {
			return d.restore(ctx, dev, p, b.Name, accept)
		}
	}
	return RestoreResult{}, &proto.Error{Kind: proto.KindInvalid, Message: "nothing has been written to this device yet, so there is nothing to undo"}
}
