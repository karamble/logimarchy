package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/karamble/logimarchy/hidpp"
	"github.com/karamble/logimarchy/lighting"
	"github.com/karamble/logimarchy/macro"
	"github.com/karamble/logimarchy/perkey"
	"github.com/karamble/logimarchy/probe"
	"github.com/karamble/logimarchy/proto"
)

// ZoneLighting is what a device's lighting zones show. With no source the
// daemon leaves the lights alone.
type ZoneLighting struct {
	// Source is "theme" to follow the Omarchy theme's keyboard colour,
	// "manual" for Manual, or "" to leave the lights as they are.
	Source string `json:"source"`
	// Effect is how the theme colour is shown: static or breathe.
	Effect string          `json:"effect,omitempty"`
	Manual lighting.Effect `json:"manual"`
}

// LightingConfig is what the devices' lights should show: each device's
// own choice, or the shared one for a device that has none.
type LightingConfig struct {
	// The shared choice, kept at the top level where lighting.json had
	// the only one before devices had their own.
	ZoneLighting
	// Devices holds the choices made for one device, by USB id, such as
	// 046d:c339.
	Devices map[string]ZoneLighting `json:"devices,omitempty"`
	// Keys colours each key of a per-key keyboard, over the zone effect.
	Keys *KeysConfig `json:"keys,omitempty"`
}

// zonesFor is what the zones of the device with this USB id show.
func (c LightingConfig) zonesFor(usbID string) ZoneLighting {
	if z, ok := c.Devices[usbID]; ok {
		return z
	}
	return c.ZoneLighting
}

// followsTheme reports whether any light takes the theme's colour.
func (c LightingConfig) followsTheme() bool {
	if c.Source == "theme" || (c.Keys.shows() && c.Keys.Base == "theme") {
		return true
	}
	if c.Keys.shows() && c.Keys.Pattern != nil && slices.Contains(c.Keys.Pattern.Colors, "theme") {
		return true
	}
	for _, z := range c.Devices {
		if z.Source == "theme" {
			return true
		}
	}
	return false
}

// KeysConfig is a per-key layout: every key in the base colour, and the
// keys named in Colors in theirs.
type KeysConfig struct {
	// Base is "theme" for the theme's colour, or a colour like #ff8800.
	Base string `json:"base"`
	// Colors maps "type:id" in hex, such as "1:1a" for W, to a colour.
	Colors map[string]string `json:"colors,omitempty"`
	// Layout is "iso" for an ISO board; anything else draws ANSI. The
	// keyboard cannot say which it is.
	Layout string `json:"layout,omitempty"`
	// Pattern, when set, colours the keys in place of Base: a gradient in
	// chosen colours, or a flow of them across the keyboard. Colors still
	// paint their keys over it.
	Pattern *KeyPattern `json:"pattern,omitempty"`
	// Off keeps the layout but shows the keyboard's own effect instead.
	// The keyboard shows one or the other, whichever was sent last: once
	// keys are coloured one by one its effect stops, and the effect sent
	// again covers every key (docs/hardware-tests.md).
	Off bool `json:"off,omitempty"`
}

// shows reports whether the keys are coloured one by one, over the effect.
func (kc *KeysConfig) shows() bool { return kc != nil && !kc.Off }

// KeyPattern is a gradient or a flow, as the settings keep it.
type KeyPattern struct {
	Kind string `json:"kind"`
	// Colors are two to four stops: colours like #ff8800, or "theme".
	Colors    []string `json:"colors"`
	Direction string   `json:"direction,omitempty"`
	// PeriodMs is how long a flow takes to pass once; 4000 when unset.
	PeriodMs int `json:"periodMs,omitempty"`
}

// pattern resolves a KeyPattern, the theme's colour included.
func (d *Daemon) pattern(kp KeyPattern) (perkey.Pattern, error) {
	p := perkey.Pattern{Kind: kp.Kind, Direction: kp.Direction, Period: time.Duration(kp.PeriodMs) * time.Millisecond}
	if p.Kind == perkey.PatternFlow && kp.PeriodMs == 0 {
		p.Period = 4 * time.Second
	}
	for _, c := range kp.Colors {
		if c == "theme" {
			d.mu.Lock()
			c = d.themeRGB
			d.mu.Unlock()
		}
		rgb, err := lighting.ParseColor(c)
		if err != nil {
			return p, err
		}
		p.Colors = append(p.Colors, perkey.Color(rgb))
	}
	return p, p.Check()
}

// keyName is how a key is named in KeysConfig.
func keyName(k perkey.Key) string { return fmt.Sprintf("%x:%02x", k.Type, k.ID) }

// keyColors resolves a layout against a keyboard's keys, a flow as it is at
// time t.
func (d *Daemon) keyColors(in perkey.Info, kc KeysConfig, t time.Duration) (map[perkey.Key]perkey.Color, error) {
	var keys []perkey.Key
	for _, k := range in.Keys {
		if k.Type != perkey.TypeIndicators {
			keys = append(keys, k)
		}
	}
	out := map[perkey.Key]perkey.Color{}
	if kc.Pattern != nil {
		p, err := d.pattern(*kc.Pattern)
		if err != nil {
			return nil, fmt.Errorf("the pattern: %w", err)
		}
		out = p.Paint(keys, perkey.PositionsOf(in, kc.Layout == "iso"), t)
	} else {
		base := kc.Base
		if base == "theme" {
			d.mu.Lock()
			base = d.themeRGB
			d.mu.Unlock()
		}
		baseRGB, err := lighting.ParseColor(base)
		if err != nil {
			return nil, fmt.Errorf("the base colour: %w", err)
		}
		for _, k := range keys {
			out[k] = perkey.Color(baseRGB)
		}
	}
	for _, k := range keys {
		if v, ok := kc.Colors[keyName(k)]; ok {
			rgb, err := lighting.ParseColor(v)
			if err != nil {
				return nil, fmt.Errorf("key %s: %w", keyName(k), err)
			}
			out[k] = perkey.Color(rgb)
		}
	}
	return out, nil
}

// labelFor names a key as the desktop's keyboard layout types it, so a
// German board is drawn with Z where US has Y, and with its umlauts: a
// character key shows its character, and right Alt shows AltGr where the
// layout has one.
func labelFor(c perkey.Cap, l *macro.Layout) string {
	if c.Key.Type != perkey.TypeKeys {
		return c.Label
	}
	if c.Key.ID == 0xE6 && l.AltGr {
		return "AltGr"
	}
	code, ok := macro.UsageCode(c.Key.ID)
	if !ok {
		return c.Label
	}
	r, ok := l.Char(code)
	if !ok {
		return c.Label
	}
	return strings.ToUpper(string(r))
}

const lightingFile = "lighting.json"

func (d *Daemon) loadLighting() {
	if d.opts.Store == nil {
		return
	}
	b, err := d.opts.Store.Read(lightingFile, 0o600)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			d.log.Warn("reading the lighting settings failed", "err", err)
		}
		return
	}
	var c LightingConfig
	if err := json.Unmarshal(b, &c); err != nil {
		d.log.Warn("the lighting settings do not parse", "err", err)
		return
	}
	d.mu.Lock()
	d.lightCfg = c
	d.mu.Unlock()
}

func (d *Daemon) saveLighting(c LightingConfig) error {
	if d.opts.Store == nil {
		return errors.New("no config directory to keep the lighting settings in")
	}
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return d.opts.Store.Write(lightingFile, append(b, '\n'), 0o600)
}

// themeDir is the active Omarchy theme, which a theme switch replaces.
func themeDir() string {
	state := os.Getenv("XDG_STATE_HOME")
	if state == "" || !filepath.IsAbs(state) {
		home, _ := os.UserHomeDir()
		state = filepath.Join(home, ".local", "state")
	}
	return filepath.Join(state, "omarchy", "current", "theme")
}

// readSmall reads a short file without following a link at its last step.
func readSmall(path string) (string, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return "", err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 64*1024))
	return string(b), err
}

var (
	hexColor    = regexp.MustCompile(`^#?([0-9a-fA-F]{6})$`)
	accentEntry = regexp.MustCompile(`(?m)^\s*accent\s*=\s*"(#?[0-9a-fA-F]{6})"`)
)

// themeColor reads the active theme's keyboard colour, which Omarchy itself
// pushes to the keyboards it supports, and falls back to the theme's accent.
func themeColor(dir string) (string, error) {
	if s, err := readSmall(filepath.Join(dir, "keyboard.rgb")); err == nil {
		if m := hexColor.FindStringSubmatch(strings.TrimSpace(s)); m != nil {
			return "#" + strings.ToLower(m[1]), nil
		}
	}
	s, err := readSmall(filepath.Join(dir, "colors.toml"))
	if err != nil {
		return "", fmt.Errorf("the theme has neither a keyboard colour nor colours: %w", err)
	}
	if m := accentEntry.FindStringSubmatch(s); m != nil {
		return "#" + strings.ToLower(strings.TrimPrefix(m[1], "#")), nil
	}
	return "", errors.New("the theme names no accent colour")
}

// refreshTheme reads the theme colour again.
func (d *Daemon) refreshTheme() {
	dir := d.opts.ThemeDir
	if dir == "" {
		dir = themeDir()
	}
	c, err := themeColor(dir)
	if err != nil {
		d.log.Warn("reading the theme colour failed", "err", err)
		return
	}
	d.mu.Lock()
	d.themeRGB = c
	d.mu.Unlock()
}

// desired is the effect the lights of the device with this USB id should
// show now, if any.
func (d *Daemon) desired(usbID string) (lighting.Effect, bool) {
	// A per-app rule's colour holds over everything chosen.
	if e, ok := d.ruleLight(); ok {
		return e, true
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	z := d.lightCfg.zonesFor(usbID)
	switch z.Source {
	case "theme":
		if d.themeRGB == "" {
			return lighting.Effect{}, false
		}
		name := z.Effect
		if name == "" {
			name = "static"
		}
		return lighting.Effect{Name: name, Color: d.themeRGB}, true
	case "manual":
		return z.Manual, z.Manual.Name != ""
	}
	return lighting.Effect{}, false
}

// zonesOf turns the probe's zones into lighting zones.
func zonesOf(p probe.Device) []lighting.Zone {
	var out []lighting.Zone
	for _, z := range p.Lighting {
		zone := lighting.Zone{Index: z.Zone, Location: z.Location}
		if z.Feature == "0x8071" {
			zone.Feature = lighting.FeatureRGB
		}
		for _, e := range z.Effects {
			if v, err := strconv.ParseUint(strings.TrimPrefix(e, "0x"), 16, 16); err == nil {
				zone.Effects = append(zone.Effects, uint16(v))
			}
		}
		out = append(out, zone)
	}
	return out
}

// lightUp shows the desired effect on every zone of one device, for now:
// nothing is written to its memory. It runs on the device's actor.
func (d *Daemon) lightUp(ctx context.Context, dev *hidpp.Device, p probe.Device) error {
	// The game lock's keys are set with the lights: after every probe,
	// so a keyboard that arrives or wakes has them again.
	if err := d.applyGameMode(ctx, dev, p); err != nil {
		d.log.Warn("setting the game mode keys failed", "err", err)
	}
	e, ok := d.desired(p.Node.USBID)
	var errs []error
	if ok {
		for _, z := range zonesOf(p) {
			if err := lighting.Apply(ctx, dev, z, lighting.Closest(z, e), false); err != nil {
				errs = append(errs, err)
			}
		}
	}
	// A per-key layout goes over the zone effect, unless a per-app rule's
	// colour holds, which would not show under it.
	d.mu.Lock()
	kc := d.lightCfg.Keys
	ruled := d.apps.light != nil
	d.mu.Unlock()
	if kc.shows() && p.PerKey != nil && !ruled {
		colors, err := d.keyColors(*p.PerKey, *kc, d.flowClock())
		if err == nil && p.PerKey.V2 {
			// Keys of an 0x8081 keyboard show their own colours only over a
			// static effect, which takes the colour most keys have.
			err = staticUnder(ctx, dev, zonesOf(p), colors)
		}
		if err == nil {
			err = perkey.Apply(ctx, dev, *p.PerKey, colors)
		}
		if err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// staticUnder sets every 0x8071 zone to a static colour, the one most keys
// in colors have.
func staticUnder(ctx context.Context, dev *hidpp.Device, zones []lighting.Zone, colors map[perkey.Key]perkey.Color) error {
	count := map[perkey.Color]int{}
	var base perkey.Color
	for _, c := range colors {
		count[c]++
		if count[c] > count[base] || (count[c] == count[base] && slices.Compare(c[:], base[:]) < 0) {
			base = c
		}
	}
	e := lighting.Effect{Name: "static", Color: fmt.Sprintf("#%02x%02x%02x", base[0], base[1], base[2])}
	for _, z := range zones {
		if z.Feature != lighting.FeatureRGB {
			continue
		}
		if err := lighting.Apply(ctx, dev, z, lighting.Closest(z, e), false); err != nil {
			return err
		}
	}
	return nil
}

// lightAll shows the desired effect on every device, or with only set, on
// the device with that USB id.
func (d *Daemon) lightAll(ctx context.Context, only string) error {
	d.mu.Lock()
	actors := make([]*actor, 0, len(d.actors))
	for _, a := range d.actors {
		actors = append(actors, a)
	}
	d.mu.Unlock()
	var errs []error
	for _, a := range actors {
		snap := a.snapshot()
		if len(snap.Lighting) == 0 && snap.PerKey == nil {
			continue
		}
		if only != "" && snap.Node.USBID != only {
			continue
		}
		err := a.do(ctx, func(c context.Context, dev *hidpp.Device) error { return d.lightUp(c, dev, snap) })
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", snap.Name, err))
		}
	}
	return errors.Join(errs...)
}

// saveLightingToDevices makes the shown effect permanent, on every device
// or with only set on the device with that USB id: a keyboard keeps it in
// its own memory, a mouse with onboard profiles in the LED blocks of its
// active profile, written like any other profile edit.
func (d *Daemon) saveLightingToDevices(ctx context.Context, only string, accept bool) (map[string]any, error) {
	if err := d.othersBlock(); err != nil {
		return nil, err
	}
	d.mu.Lock()
	actors := make([]*actor, 0, len(d.actors))
	for _, a := range d.actors {
		actors = append(actors, a)
	}
	d.mu.Unlock()
	saved := map[string]any{}
	var errs []error
	for _, a := range actors {
		snap := a.snapshot()
		zones := zonesOf(snap)
		if len(zones) == 0 || (only != "" && snap.Node.USBID != only) {
			continue
		}
		e, ok := d.desired(snap.Node.USBID)
		if !ok {
			if only != "" {
				return nil, &proto.Error{Kind: proto.KindInvalid, Message: "no lighting is chosen for this device yet"}
			}
			continue
		}
		if snap.Onboard == nil && zones[0].Feature == lighting.FeatureRGB {
			// No reference keeps an 0x8071 effect in a device's memory, so
			// this program does not try; the helper shows it while it runs.
			if only != "" {
				return nil, &proto.Error{Kind: proto.KindUnsupported, Message: "this device's lighting cannot be kept in its memory yet; it shows while Logimarchy runs"}
			}
			continue
		}
		var res any
		err := a.do(ctx, func(c context.Context, dev *hidpp.Device) error {
			if snap.Onboard == nil {
				for _, z := range zones {
					if err := lighting.Apply(c, dev, z, lighting.Closest(z, e), true); err != nil {
						return err
					}
				}
				res = "kept in the device"
				return nil
			}
			blocks := map[int][11]byte{}
			for _, z := range zones {
				b, err := lighting.Closest(z, e).Block()
				if err != nil {
					return err
				}
				blocks[len(zones)-1-z.Index] = b
			}
			r, err := d.editProfile(c, dev, snap, editArgs{Profile: snap.Onboard.Profile, LEDBlocks: blocks, Accept: accept})
			res = r
			return err
		})
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", snap.Name, err))
			continue
		}
		saved[keyOf(snap)] = res
	}
	return saved, errors.Join(errs...)
}

// lightingOp answers the lighting ops.
func (d *Daemon) lightingOp(ctx context.Context, op string, args json.RawMessage) (any, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	switch op {
	case "lighting.get":
		var a struct {
			Device string `json:"device"`
		}
		if len(args) > 0 {
			if err := json.Unmarshal(args, &a); err != nil {
				return nil, &proto.Error{Kind: proto.KindInvalid, Message: "the arguments do not parse: " + err.Error()}
			}
		}
		usbID, err := d.lightingDevice(a.Device)
		if err != nil {
			return nil, err
		}
		d.mu.Lock()
		defer d.mu.Unlock()
		_, own := d.lightCfg.Devices[usbID]
		return map[string]any{"config": d.lightCfg.zonesFor(usbID), "own": own, "all": d.lightCfg, "themeColor": d.themeRGB}, nil
	case "lighting.set":
		// Device, when given, sets that device's lighting and leaves the
		// others as they are; without it the shared choice is set.
		var c struct {
			ZoneLighting
			Device string `json:"device"`
		}
		if err := json.Unmarshal(args, &c); err != nil {
			return nil, &proto.Error{Kind: proto.KindInvalid, Message: "the arguments do not parse: " + err.Error()}
		}
		usbID, err := d.lightingDevice(c.Device)
		if err != nil {
			return nil, err
		}
		switch c.Source {
		case "", "theme":
		case "manual":
			if _, err := c.Manual.Params(); err != nil {
				return nil, &proto.Error{Kind: proto.KindInvalid, Message: err.Error()}
			}
		default:
			return nil, &proto.Error{Kind: proto.KindInvalid, Message: fmt.Sprintf("%q is not a lighting source", c.Source)}
		}
		if c.Effect != "" && c.Effect != "static" && c.Effect != "breathe" {
			return nil, &proto.Error{Kind: proto.KindInvalid, Message: fmt.Sprintf("the theme colour cannot be shown as %q", c.Effect)}
		}
		// The per-key layout is set on its own; choosing a source keeps it.
		d.mu.Lock()
		next := d.lightCfg
		next.Devices = maps.Clone(d.lightCfg.Devices)
		d.mu.Unlock()
		if usbID == "" {
			next.ZoneLighting = c.ZoneLighting
		} else {
			if next.Devices == nil {
				next.Devices = map[string]ZoneLighting{}
			}
			next.Devices[usbID] = c.ZoneLighting
		}
		if err := d.saveLighting(next); err != nil {
			return nil, err
		}
		d.mu.Lock()
		d.lightCfg = next
		d.mu.Unlock()
		if c.Source == "theme" {
			d.refreshTheme()
		}
		err = d.lightAll(ctx, usbID)
		d.broadcast("lighting", map[string]any{"config": next})
		return map[string]any{"config": c.ZoneLighting}, err
	case "lighting.save":
		var a struct {
			Device string `json:"device"`
			Accept bool   `json:"accept"`
		}
		if len(args) > 0 {
			if err := json.Unmarshal(args, &a); err != nil {
				return nil, &proto.Error{Kind: proto.KindInvalid, Message: "the arguments do not parse: " + err.Error()}
			}
		}
		usbID, err := d.lightingDevice(a.Device)
		if err != nil {
			return nil, err
		}
		return d.saveLightingToDevices(ctx, usbID, a.Accept)
	case "lighting.brightness":
		var a struct {
			Device string `json:"device"`
			Value  int    `json:"value"`
		}
		return d.withDevice(ctx, args, &a, &a.Device, 10*time.Second, func(c context.Context, dev *hidpp.Device, p probe.Device) (any, error) {
			if p.Brightness == nil {
				return nil, &proto.Error{Kind: proto.KindUnsupported, Message: "this device has no brightness control"}
			}
			if err := lighting.SetBrightnessTo(c, dev, *p.Brightness, a.Value); err != nil {
				return nil, &proto.Error{Kind: proto.KindInvalid, Message: err.Error()}
			}
			return map[string]int{"brightness": a.Value}, nil
		})
	case "keys.layout":
		var a struct {
			Device string `json:"device"`
		}
		if len(args) > 0 {
			if err := json.Unmarshal(args, &a); err != nil {
				return nil, &proto.Error{Kind: proto.KindInvalid, Message: "the arguments do not parse: " + err.Error()}
			}
		}
		ac := d.actorFor(a.Device)
		if ac == nil || ac.snapshot().PerKey == nil {
			return nil, &proto.Error{Kind: "no_device", Message: fmt.Sprintf("no per-key keyboard %q is connected", a.Device)}
		}
		d.mu.Lock()
		kc := d.lightCfg.Keys
		d.mu.Unlock()
		iso := kc != nil && kc.Layout == "iso"
		layout := d.macros.Layout()
		var rows [][]map[string]any
		for _, row := range perkey.Layout(*ac.snapshot().PerKey, iso) {
			var out []map[string]any
			for _, c := range row {
				key := map[string]any{"name": keyName(c.Key), "label": labelFor(c, layout), "w": c.W, "gap": c.Gap}
				if c.H > 1 {
					key["h"] = c.H
				}
				out = append(out, key)
			}
			rows = append(rows, out)
		}
		// What each key shows, a flow as it starts, so the panel can draw
		// a pattern it does not compute itself.
		shown := map[string]string{}
		if kc != nil {
			if colors, err := d.keyColors(*ac.snapshot().PerKey, *kc, 0); err == nil {
				for k, c := range colors {
					shown[keyName(k)] = fmt.Sprintf("#%02x%02x%02x", c[0], c[1], c[2])
				}
			}
		}
		return map[string]any{"rows": rows, "keys": kc, "iso": iso, "keyLayout": layout.Name, "shown": shown}, nil
	case "keys.set":
		var kc KeysConfig
		if err := json.Unmarshal(args, &kc); err != nil {
			return nil, &proto.Error{Kind: proto.KindInvalid, Message: "the arguments do not parse: " + err.Error()}
		}
		if kc.Layout != "" && kc.Layout != "ansi" && kc.Layout != "iso" {
			return nil, &proto.Error{Kind: proto.KindInvalid, Message: fmt.Sprintf("%q is neither ansi nor iso", kc.Layout)}
		}
		if kc.Pattern != nil {
			if _, err := d.pattern(*kc.Pattern); err != nil {
				return nil, &proto.Error{Kind: proto.KindInvalid, Message: "the pattern: " + err.Error()}
			}
		} else if kc.Base != "theme" {
			if _, err := lighting.ParseColor(kc.Base); err != nil {
				return nil, &proto.Error{Kind: proto.KindInvalid, Message: "the base colour: " + err.Error()}
			}
		}
		if len(kc.Colors) > 512 {
			return nil, &proto.Error{Kind: proto.KindInvalid, Message: "more key colours than any keyboard has"}
		}
		for name, v := range kc.Colors {
			if _, err := lighting.ParseColor(v); err != nil || len(name) > 8 {
				return nil, &proto.Error{Kind: proto.KindInvalid, Message: fmt.Sprintf("key %q: not a colour", name)}
			}
		}
		return d.updateKeys(ctx, &kc)
	case "keys.clear":
		return d.updateKeys(ctx, nil)
	case "keys.mode":
		// Per key on or off, keeping the layout either way, so switching
		// back brings it again. On with no layout yet starts one in the
		// theme's colour.
		var a struct {
			On bool `json:"on"`
		}
		if err := json.Unmarshal(args, &a); err != nil {
			return nil, &proto.Error{Kind: proto.KindInvalid, Message: "the arguments do not parse: " + err.Error()}
		}
		d.mu.Lock()
		var kc *KeysConfig
		if d.lightCfg.Keys != nil {
			c := *d.lightCfg.Keys
			kc = &c
		}
		d.mu.Unlock()
		if kc == nil {
			if !a.On {
				d.mu.Lock()
				c := d.lightCfg
				d.mu.Unlock()
				return map[string]any{"config": c}, nil
			}
			kc = &KeysConfig{Base: "theme"}
		}
		kc.Off = !a.On
		return d.updateKeys(ctx, kc)
	case "theme.changed":
		d.refreshTheme()
		d.mu.Lock()
		follow := d.lightCfg.followsTheme()
		d.mu.Unlock()
		if !follow {
			return map[string]bool{"applied": false}, nil
		}
		return map[string]bool{"applied": true}, d.lightAll(ctx, "")
	}
	return nil, &proto.Error{Kind: proto.KindUnsupported, Message: fmt.Sprintf("unknown op %q", op)}
}

// updateKeys stores a per-key layout, or none, and lights every device.
func (d *Daemon) updateKeys(ctx context.Context, kc *KeysConfig) (any, error) {
	d.mu.Lock()
	c := d.lightCfg
	c.Keys = kc
	d.mu.Unlock()
	if err := d.saveLighting(c); err != nil {
		return nil, err
	}
	d.mu.Lock()
	d.lightCfg = c
	d.mu.Unlock()
	if kc.shows() && kc.Base == "theme" {
		d.refreshTheme()
	}
	err := d.lightAll(ctx, "")
	d.broadcast("lighting", map[string]any{"config": c})
	return map[string]any{"config": c}, err
}

// lightingDevice resolves the device a lighting op names, by its key, to
// the USB id its lighting is kept under. No device means the shared
// choice.
func (d *Daemon) lightingDevice(key string) (string, error) {
	if key == "" {
		return "", nil
	}
	a := d.actorFor(key)
	if a == nil {
		return "", &proto.Error{Kind: "no_device", Message: fmt.Sprintf("no device %q is connected", key)}
	}
	return a.snapshot().Node.USBID, nil
}

// isLightingOp reports whether op is one lightingOp answers.
func isLightingOp(op string) bool {
	switch op {
	case "lighting.get", "lighting.set", "lighting.save", "lighting.brightness", "theme.changed", "keys.layout", "keys.set", "keys.clear", "keys.mode":
		return true
	}
	return false
}
