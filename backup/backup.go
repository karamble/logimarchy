// Package backup snapshots a device's onboard profile memory to a file, so
// anything written to the device later can be put back exactly.
//
// A snapshot holds every sector the device will hand over, as read, with
// the description, mode and active profile that were in force. Sectors are
// stored as they came, damaged ones included and flagged, because a backup
// that cleans up what it read is no longer a record of the device. Files are
// created exclusively under ~/.config/logimarchy/backups/, so one backup can
// never replace another.
package backup

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"time"

	"github.com/karamble/logimarchy/hidpp"
	"github.com/karamble/logimarchy/onboard"
	"github.com/karamble/logimarchy/store"
)

// Format is the version of the file layout.
const Format = 1

// createdLayout is RFC 3339 with milliseconds, which time.RFC3339 parses.
const createdLayout = "2006-01-02T15:04:05.000Z07:00"

// Device identifies what a backup was taken from.
type Device struct {
	ID       string           `json:"id"`
	Name     string           `json:"name"`
	UnitID   string           `json:"unitId,omitempty"`
	Firmware []hidpp.Firmware `json:"firmware,omitempty"`
}

// Backup is one snapshot.
type Backup struct {
	Format         int                 `json:"format"`
	Created        string              `json:"created"`
	Reason         string              `json:"reason"`
	Device         Device              `json:"device"`
	Description    onboard.Description `json:"description"`
	DescriptionRaw string              `json:"descriptionRaw"`
	Mode           string              `json:"mode"`
	CurrentProfile int                 `json:"currentProfile"`
	DPIIndex       int                 `json:"dpiIndex"`
	// Sectors maps a sector, as four hex digits, to its bytes in hex.
	Sectors map[string]string `json:"sectors"`
	// Blank lists user sectors that were never written: every byte 0xFF.
	Blank []string `json:"blank,omitempty"`
	// Empty lists user sectors holding only zeros, as the unused ones past
	// the profiles do on a G502.
	Empty []string `json:"empty,omitempty"`
	// Invalid lists written user sectors whose checksum does not match.
	Invalid []string `json:"invalid,omitempty"`
	// Factory lists the ROM sectors read. They carry no checksum, so none
	// is checked.
	Factory []string `json:"factory,omitempty"`
	// Refused maps sectors the device would not hand over to its answer.
	Refused map[string]string `json:"refused,omitempty"`
}

// Take reads everything onboard from dev. A sector the device refuses is
// recorded and skipped; anything else that fails, such as the device going
// away, aborts the backup.
func Take(ctx context.Context, dev *hidpp.Device, who Device, reason string, now time.Time) (*Backup, error) {
	raw, err := dev.Call(ctx, onboard.Feature, 0)
	if err != nil {
		return nil, fmt.Errorf("backup: reading the description: %w", err)
	}
	desc, err := onboard.ParseDescription(raw)
	if err != nil {
		return nil, err
	}
	b := &Backup{
		Format:         Format,
		Created:        now.UTC().Format(createdLayout),
		Reason:         reason,
		Device:         who,
		Description:    desc,
		DescriptionRaw: hex.EncodeToString(raw[:11]),
		Sectors:        map[string]string{},
		Refused:        map[string]string{},
	}
	mode, err := onboard.ReadMode(ctx, dev)
	if err != nil {
		return nil, fmt.Errorf("backup: reading the mode: %w", err)
	}
	b.Mode = onboard.ModeName(mode)
	if b.CurrentProfile, err = onboard.ReadCurrentProfile(ctx, dev); err != nil {
		return nil, fmt.Errorf("backup: reading the active profile: %w", err)
	}
	if b.DPIIndex, err = onboard.ReadDPIIndex(ctx, dev); err != nil {
		return nil, fmt.Errorf("backup: reading the DPI index: %w", err)
	}

	for _, s := range desc.Sectors() {
		key := fmt.Sprintf("%04x", s)
		data, err := onboard.ReadSector(ctx, dev, s, desc.SectorSize)
		if e, ok := errors.AsType[*hidpp.Error](err); ok {
			b.Refused[key] = e.Error()
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("backup: %w", err)
		}
		b.Sectors[key] = hex.EncodeToString(data)
		switch {
		case s >= onboard.ROMBase:
			b.Factory = append(b.Factory, key)
		case onboard.Blank(data):
			b.Blank = append(b.Blank, key)
		case onboard.Empty(data):
			b.Empty = append(b.Empty, key)
		case !onboard.Valid(data):
			b.Invalid = append(b.Invalid, key)
		}
	}
	if len(b.Refused) == 0 {
		b.Refused = nil
	}
	return b, nil
}

// Digests returns a short SHA-256 of each sector, for comparing two backups
// at a glance.
func (b *Backup) Digests() map[string]string {
	out := map[string]string{}
	for s, h := range b.Sectors {
		raw, _ := hex.DecodeString(h)
		sum := sha256.Sum256(raw)
		out[s] = hex.EncodeToString(sum[:8])
	}
	return out
}

// SectorList returns the sectors held, sorted.
func (b *Backup) SectorList() []string {
	var s []string
	for k := range b.Sectors {
		s = append(s, k)
	}
	sort.Strings(s)
	return s
}

var unsafeChars = regexp.MustCompile(`[^a-z0-9-]+`)

// Save writes the backup under backups/<product>-<unit>/ in d, named by the
// time it was taken and the reason, and returns the path written.
func (b *Backup) Save(d *store.Dir) (string, error) {
	created, err := time.Parse(time.RFC3339, b.Created)
	if err != nil {
		return "", fmt.Errorf("backup: unreadable creation time %q", b.Created)
	}
	reason := unsafeChars.ReplaceAllString(b.Reason, "-")
	if reason == "" {
		reason = "manual"
	}
	dir := Dir(b.Device.ID, b.Device.UnitID)
	if err := d.MkdirAll(dir); err != nil {
		return "", fmt.Errorf("backup: %w", err)
	}
	data, err := json.MarshalIndent(b, "", "  ")
	if err != nil {
		return "", err
	}
	data = append(data, '\n')
	// Millisecond precision, so two backups in the same second do not
	// collide; Create refuses to replace one that does.
	name := path.Join(dir, created.UTC().Format("20060102T150405.000Z")+"-"+reason+".json")
	if err := d.Create(name, data, 0o600); err != nil {
		return "", fmt.Errorf("backup: %w", err)
	}
	return path.Join(d.Path(), name), nil
}

// Dir is where the backups of one device are kept, under the config
// directory: backups/<product>-<unit>.
func Dir(id, unit string) string {
	device := unsafeChars.ReplaceAllString(id+"-"+unit, "")
	if unit == "" {
		device = unsafeChars.ReplaceAllString(id, "")
	}
	return path.Join("backups", device)
}

// Parse reads a backup file.
func Parse(data []byte) (*Backup, error) {
	var b Backup
	if err := json.Unmarshal(data, &b); err != nil {
		return nil, fmt.Errorf("backup: the file does not parse: %w", err)
	}
	if b.Format != Format {
		return nil, fmt.Errorf("backup: format %d, this program reads %d", b.Format, Format)
	}
	return &b, nil
}

// Plan returns the writes that put the backup's user sectors back over the
// memory as it is now, which read returns sector by sector: only sectors
// that differ, profiles first and the directory last, so a profile is in
// place before the directory names it. A sector the backup holds damaged,
// its checksum wrong, is never written back; it is skipped and named.
func (b *Backup) Plan(read func(uint16) ([]byte, error)) (changes []onboard.Change, skipped []string, err error) {
	var dir *onboard.Change
	for _, key := range b.SectorList() {
		sector64, perr := strconv.ParseUint(key, 16, 16)
		if perr != nil {
			return nil, nil, fmt.Errorf("backup: %q is not a sector", key)
		}
		sector := uint16(sector64)
		if sector >= onboard.ROMBase {
			continue
		}
		if slices.Contains(b.Invalid, key) {
			skipped = append(skipped, key)
			continue
		}
		want, herr := hex.DecodeString(b.Sectors[key])
		if herr != nil || len(want) != b.Description.SectorSize {
			return nil, nil, fmt.Errorf("backup: sector %s does not hold %d bytes", key, b.Description.SectorSize)
		}
		cur, rerr := read(sector)
		if rerr != nil {
			return nil, nil, rerr
		}
		if bytes.Equal(cur, want) {
			continue
		}
		c := onboard.Change{Sector: sector, Old: cur, New: want}
		if sector == 0 {
			dir = &c
			continue
		}
		changes = append(changes, c)
	}
	if dir != nil {
		changes = append(changes, *dir)
	}
	return changes, skipped, nil
}
