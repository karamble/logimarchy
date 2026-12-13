// Package probe asks a Logitech device what it is and what it can do,
// through the read-only allowlist, and says whether its interfaces can be
// opened at all. The command line prints what it finds; the daemon keeps it
// as the starting state of each device.
package probe

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/karamble/logimarchy/hidpp"
	"github.com/karamble/logimarchy/hidraw"
	"github.com/karamble/logimarchy/lighting"
	"github.com/karamble/logimarchy/onboard"
	"github.com/karamble/logimarchy/perkey"
	"github.com/karamble/logimarchy/store"
	"github.com/karamble/logimarchy/udev"
)

// NodeAccess is one Logitech HID++ interface and whether the user may open
// it. One that may not carries Add, what adding it takes, or AddError when
// no rule can be built for it.
type NodeAccess struct {
	hidraw.Node
	Access   string      `json:"access"`
	Error    string      `json:"error,omitempty"`
	Add      *udev.Grant `json:"add,omitempty"`
	AddError string      `json:"addError,omitempty"`
}

// Access is every Logitech HID++ interface on the machine, and the rule
// files adding devices put in place. Legacy is the rule an earlier guide had
// users install, which opens every Logitech interface, while it is still
// there; Lingering, once it is gone, the nodes that keep the access it gave
// until their device is plugged in again.
type Access struct {
	Rules     []string     `json:"rules"`
	Legacy    *udev.Legacy `json:"legacy,omitempty"`
	Lingering []string     `json:"lingering,omitempty"`
	// Outdated are device rules an earlier version wrote, with the
	// command that rewrites each.
	Outdated []udev.Outdated `json:"outdated,omitempty"`
	Nodes    []NodeAccess    `json:"nodes"`
	// Ready is true when every Logitech HID++ interface can be opened.
	Ready bool `json:"ready"`
}

// ScanAccess says, for each Logitech HID++ interface, whether the user may
// open it, and for each that may not, the rule that would let them. mem is
// where seeing the old rule is remembered; nil remembers nothing.
func ScanAccess(mem *store.Dir) (Access, error) {
	nodes, err := hidraw.Scan(hidraw.SysfsClass)
	if err != nil {
		return Access{}, err
	}
	r := Access{Rules: udev.Files(udev.Dir), Nodes: []NodeAccess{}, Ready: true}
	r.Legacy, r.Outdated, r.Lingering = AccessState(mem)
	// The old rule where a package would have put it is listed too.
	if r.Legacy != nil && !slices.Contains(r.Rules, r.Legacy.File) {
		r.Rules = append(r.Rules, r.Legacy.File)
	}
	if r.Rules == nil {
		r.Rules = []string{}
	}
	for _, n := range nodes {
		a := NodeAccess{Node: n, Access: "ok"}
		if err := hidraw.CanOpen(n.Path); err != nil {
			a.Access = "denied"
			if _, ok := errors.AsType[*hidraw.AccessError](err); !ok {
				a.Access = "error"
			}
			a.Error = err.Error()
			a.Add, a.AddError = GrantFor(n)
			r.Ready = false
		}
		r.Nodes = append(r.Nodes, a)
	}
	return r, nil
}

// LegacyRule is udev.FindLegacy in udev.LegacyDirs: the old rule, or nil
// when it is not there.
func LegacyRule() *udev.Legacy { return udev.FindLegacy(udev.LegacyDirs...) }

// earlierSeenFile records the boot during which a rule from an earlier
// version, the old vendor-wide one or a device rule in an earlier form, was
// last seen.
const earlierSeenFile = "earlier-rule-seen"

// BootID names the running boot, or "" when it cannot be read.
func BootID() string {
	b, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// AccessState reports the rules from an earlier version: the old
// vendor-wide rule and device rules in an earlier form, each with the
// command that takes it out or rewrites it. While any is there, that is
// remembered in mem for this boot. Once none is, and one was seen during
// this boot, it reports the nodes that keep the access it gave, such as a
// paired device's under a receiver whose rule was rewritten: that access
// lasts until a device is plugged in again or the machine restarts, and
// logging out does not end it.
func AccessState(mem *store.Dir) (*udev.Legacy, []udev.Outdated, []string) {
	boot := BootID()
	legacy, outdated := LegacyRule(), udev.FindOutdated(udev.Dir)
	if legacy != nil || len(outdated) > 0 {
		if mem != nil && boot != "" {
			if seen, err := mem.Read(earlierSeenFile, 0o600); err != nil || string(seen) != boot {
				_ = mem.Write(earlierSeenFile, []byte(boot), 0o600)
			}
		}
		return legacy, outdated, nil
	}
	if mem == nil || boot == "" {
		return nil, nil, nil
	}
	if seen, err := mem.Read(earlierSeenFile, 0o600); err != nil || string(seen) != boot {
		return nil, nil, nil
	}
	return nil, nil, Lingering(hidraw.SysfsClass, udev.Dir, func(n hidraw.Node) bool { return hidraw.CanOpen(n.Path) == nil })
}

// Lingering lists the Logitech hidraw nodes under classDir the user may
// open, as canOpen says, that no rule Logimarchy asked for in rulesDir
// explains: every interface but the HID++ one of a device added, the
// nodes made for devices paired with a receiver, and the HID++ interface
// of a device not added. After the old rule is gone these hold the access it
// gave, or access another program's rule gives, such as Solaar's.
func Lingering(classDir, rulesDir string, canOpen func(hidraw.Node) bool) []string {
	var out []string
	for _, n := range hidraw.Every(classDir, hidraw.VendorLogitech) {
		if !canOpen(n) {
			continue
		}
		if !n.Paired && n.Reports.HIDPP() {
			if g, err := udev.For(n, rulesDir); err == nil && g.Added {
				continue
			}
		}
		out = append(out, n.Name)
	}
	return out
}

// GrantFor is udev.For with the rule in udev.Dir, as a pointer for JSON, or
// the reason there is none.
func GrantFor(n hidraw.Node) (*udev.Grant, string) {
	g, err := udev.For(n, udev.Dir)
	if err != nil {
		return nil, err.Error()
	}
	return &g, ""
}

type DPI struct {
	Values  []int      `json:"values,omitempty"`
	Ranges  []DPIRange `json:"ranges,omitempty"`
	Current int        `json:"current"`
	Default int        `json:"default"`
}

type DPIRange struct {
	Min  int `json:"min"`
	Max  int `json:"max"`
	Step int `json:"step"`
}

// DecodeDPIList reads 0x2201 function 1's list: big-endian values ending in
// zero, where a value with the top three bits set is the step of a range
// running from the value before it to the value after it.
func DecodeDPIList(b []byte) ([]int, []DPIRange) {
	var vals []int
	var ranges []DPIRange
	for i := 0; i+1 < len(b); i += 2 {
		v := int(b[i])<<8 | int(b[i+1])
		if v == 0 {
			break
		}
		if v>>13 == 7 && len(vals) > 0 && i+3 < len(b) {
			end := int(b[i+2])<<8 | int(b[i+3])
			ranges = append(ranges, DPIRange{Min: vals[len(vals)-1], Max: end, Step: v & 0x1FFF})
			vals = vals[:len(vals)-1]
			i += 2
			continue
		}
		vals = append(vals, v)
	}
	if len(vals) == 0 {
		vals = nil
	}
	return vals, ranges
}

type Rate struct {
	SupportedMs []int `json:"supportedMs"`
	CurrentMs   int   `json:"currentMs"`
}

type Zone struct {
	Zone     int      `json:"zone"`
	Location int      `json:"location"`
	Effects  []string `json:"effects"`
	// Feature is "0x8071" for a cluster of a newer device, lit through
	// RGB effects; empty for an 0x8070 zone.
	Feature string `json:"feature,omitempty"`
}

type Onboard struct {
	Description onboard.Description `json:"description"`
	Layout      string              `json:"layout"`
	Mode        string              `json:"mode"`
	Profile     int                 `json:"currentProfile"`
	DPIIndex    int                 `json:"dpiIndex"`
	Directory   string              `json:"directory"`
	// Profiles are the user profiles the directory names, decoded, when the
	// layout is one this program reads.
	Profiles []onboard.Profile `json:"profiles,omitempty"`
}

type Device struct {
	Node       hidraw.Node          `json:"node"`
	Protocol   string               `json:"protocol,omitempty"`
	Name       string               `json:"name,omitempty"`
	Kind       string               `json:"kind,omitempty"`
	Info       *hidpp.Info          `json:"info,omitempty"`
	Features   []hidpp.Feature      `json:"features,omitempty"`
	DPI        *DPI                 `json:"dpi,omitempty"`
	ReportRate *Rate                `json:"reportRate,omitempty"`
	Lighting   []Zone               `json:"lighting,omitempty"`
	Brightness *lighting.Brightness `json:"brightness,omitempty"`
	Onboard    *Onboard             `json:"onboard,omitempty"`
	PerKey     *perkey.Info         `json:"perKey,omitempty"`
	Note       string               `json:"note,omitempty"`
	Errors     map[string]string    `json:"errors,omitempty"`
}

// Fail records why a section of the probe could not be read.
func (p *Device) Fail(section string, err error) {
	if p.Errors == nil {
		p.Errors = map[string]string{}
	}
	p.Errors[section] = err.Error()
}

// Run asks one device everything it will say without changing
// anything. Every call goes through the read-only allowlist.
func Run(ctx context.Context, dev *hidpp.Device, node hidraw.Node, redact bool) Device {
	p := Device{Node: node}
	major, minor, err := dev.Protocol(ctx)
	if err != nil {
		p.Fail("protocol", err)
		return p
	}
	p.Protocol = fmt.Sprintf("%d.%d", major, minor)
	if major < 2 {
		p.Note = "a receiver; devices behind it are not probed yet"
		return p
	}
	if p.Name, err = dev.Name(ctx); err != nil {
		p.Fail("name", err)
	}
	if p.Kind, err = dev.Kind(ctx); err != nil {
		p.Fail("kind", err)
	}
	if info, err := dev.Info(ctx); err != nil {
		p.Fail("info", err)
	} else {
		if redact {
			info.UnitID = ""
		}
		p.Info = &info
	}
	if p.Features, err = dev.Features(ctx); err != nil {
		p.Fail("features", err)
		return p
	}
	has := map[uint16]bool{}
	for _, f := range p.Features {
		has[f.ID] = true
	}

	if has[hidpp.FeatureAdjustableDPI] {
		if d, err := readDPI(ctx, dev); err != nil {
			p.Fail("dpi", err)
		} else {
			p.DPI = d
		}
	}
	if has[hidpp.FeatureReportRate] {
		if r, err := readRate(ctx, dev); err != nil {
			p.Fail("reportRate", err)
		} else {
			p.ReportRate = r
		}
	}
	switch {
	case has[hidpp.FeatureColorLEDEffects]:
		if z, err := readLighting(ctx, dev); err != nil {
			p.Fail("lighting", err)
		} else {
			p.Lighting = z
		}
	case has[hidpp.FeatureRGBEffects]:
		// A device with both is lit through 0x8070, which is tested on
		// hardware; 0x8071 only where it is the one there is.
		if zones, err := lighting.ZonesRGB(ctx, dev); err != nil {
			p.Fail("lighting", err)
		} else {
			for _, z := range zones {
				zone := Zone{Zone: z.Index, Location: z.Location, Effects: []string{}, Feature: "0x8071"}
				for _, e := range z.Effects {
					zone.Effects = append(zone.Effects, fmt.Sprintf("0x%04x", e))
				}
				p.Lighting = append(p.Lighting, zone)
			}
		}
	}
	if has[hidpp.FeatureBrightness] {
		if b, err := lighting.ReadBrightness(ctx, dev); err != nil {
			p.Fail("brightness", err)
		} else {
			p.Brightness = &b
		}
	}
	switch {
	case has[hidpp.FeaturePerKeyLighting]:
		if in, err := perkey.ReadInfo(ctx, dev); err != nil {
			p.Fail("perKey", err)
		} else {
			p.PerKey = &in
		}
	case has[hidpp.FeaturePerKeyLightingV2]:
		if in, err := perkey.ReadInfoV2(ctx, dev); err != nil {
			p.Fail("perKey", err)
		} else {
			p.PerKey = &in
		}
	}
	if has[hidpp.FeatureOnboardProfiles] {
		if o, err := readOnboard(ctx, dev); err != nil {
			p.Fail("onboard", err)
		} else {
			p.Onboard = o
		}
	}
	return p
}

func readDPI(ctx context.Context, dev *hidpp.Device) (*DPI, error) {
	list, err := dev.Call(ctx, hidpp.FeatureAdjustableDPI, 1, 0)
	if err != nil {
		return nil, err
	}
	d := &DPI{}
	if len(list) > 1 {
		d.Values, d.Ranges = DecodeDPIList(list[1:])
	}
	cur, err := dev.Call(ctx, hidpp.FeatureAdjustableDPI, 2, 0)
	if err != nil {
		return nil, err
	}
	if len(cur) >= 5 {
		d.Current = int(cur[1])<<8 | int(cur[2])
		d.Default = int(cur[3])<<8 | int(cur[4])
	}
	return d, nil
}

func readRate(ctx context.Context, dev *hidpp.Device) (*Rate, error) {
	list, err := dev.Call(ctx, hidpp.FeatureReportRate, 0)
	if err != nil {
		return nil, err
	}
	cur, err := dev.Call(ctx, hidpp.FeatureReportRate, 1)
	if err != nil {
		return nil, err
	}
	r := &Rate{SupportedMs: []int{}}
	for bit := range 8 {
		if len(list) > 0 && list[0]&(1<<bit) != 0 {
			r.SupportedMs = append(r.SupportedMs, bit+1)
		}
	}
	if len(cur) > 0 {
		r.CurrentMs = int(cur[0])
	}
	return r, nil
}

// readLighting lists each 0x8070 zone and the effect ids it offers.
func readLighting(ctx context.Context, dev *hidpp.Device) ([]Zone, error) {
	info, err := dev.Call(ctx, hidpp.FeatureColorLEDEffects, 0)
	if err != nil {
		return nil, err
	}
	if len(info) < 1 {
		return nil, fmt.Errorf("short reply to the lighting info")
	}
	var zones []Zone
	for z := 0; z < int(info[0]) && z < 16; z++ {
		zi, err := dev.Call(ctx, hidpp.FeatureColorLEDEffects, 1, byte(z))
		if err != nil {
			return nil, err
		}
		if len(zi) < 4 {
			return nil, fmt.Errorf("short reply for zone %d", z)
		}
		zone := Zone{Zone: z, Location: int(zi[1])<<8 | int(zi[2]), Effects: []string{}}
		for e := 0; e < int(zi[3]) && e < 32; e++ {
			ei, err := dev.Call(ctx, hidpp.FeatureColorLEDEffects, 2, byte(z), byte(e))
			if err != nil {
				return nil, err
			}
			if len(ei) >= 4 {
				zone.Effects = append(zone.Effects, fmt.Sprintf("0x%04x", int(ei[2])<<8|int(ei[3])))
			}
		}
		zones = append(zones, zone)
	}
	return zones, nil
}

func readOnboard(ctx context.Context, dev *hidpp.Device) (*Onboard, error) {
	desc, err := onboard.ReadDescription(ctx, dev)
	if err != nil {
		return nil, err
	}
	o := &Onboard{Description: desc, Layout: desc.Layout()}
	mode, err := onboard.ReadMode(ctx, dev)
	if err != nil {
		return nil, err
	}
	o.Mode = onboard.ModeName(mode)
	if o.Profile, err = onboard.ReadCurrentProfile(ctx, dev); err != nil {
		return nil, err
	}
	if o.DPIIndex, err = onboard.ReadDPIIndex(ctx, dev); err != nil {
		return nil, err
	}
	dir, err := onboard.ReadSector(ctx, dev, 0, desc.SectorSize)
	switch {
	case err != nil:
		o.Directory = "unreadable: " + err.Error()
	case onboard.Blank(dir):
		o.Directory = "never written"
	case onboard.Valid(dir):
		o.Directory = "valid"
	default:
		o.Directory = "checksum does not match"
	}
	if o.Directory == "valid" && desc.Decodable() {
		profiles, err := onboard.ReadProfiles(ctx, dev, desc)
		if err != nil {
			return nil, err
		}
		if err := onboard.ReadMacros(ctx, dev, desc, profiles); err != nil {
			return nil, err
		}
		o.Profiles = profiles
	}
	return o, nil
}

// Live re-reads only what a button press changes: the active profile, the
// DPI slot and the DPI the sensor runs at. It updates p in place and is
// what the daemon runs when the device reports a change.
func Live(ctx context.Context, dev *hidpp.Device, p *Device) error {
	if p.Onboard != nil {
		mode, err := onboard.ReadMode(ctx, dev)
		if err != nil {
			return err
		}
		p.Onboard.Mode = onboard.ModeName(mode)
		if p.Onboard.Profile, err = onboard.ReadCurrentProfile(ctx, dev); err != nil {
			return err
		}
		if p.Onboard.DPIIndex, err = onboard.ReadDPIIndex(ctx, dev); err != nil {
			return err
		}
	}
	if p.DPI != nil {
		cur, err := dev.Call(ctx, hidpp.FeatureAdjustableDPI, 2, 0)
		if err != nil {
			return err
		}
		if len(cur) >= 3 {
			p.DPI.Current = int(cur[1])<<8 | int(cur[2])
		}
	}
	return nil
}

// Has reports whether the device has a feature, from the probe's list.
func (p *Device) Has(id uint16) bool {
	for _, f := range p.Features {
		if f.ID == id {
			return true
		}
	}
	return false
}

// FeatureID returns the id of the feature at index idx, from the probe's
// feature table, and whether the table has it.
func (p *Device) FeatureID(idx byte) (uint16, bool) {
	for _, f := range p.Features {
		if f.Index == idx {
			return f.ID, true
		}
	}
	return 0, false
}
