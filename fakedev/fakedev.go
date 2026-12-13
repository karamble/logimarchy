// Package fakedev emulates a HID++ 2.0 device for tests.
//
// It answers over one end of a net.Pipe, which delivers each write to a
// single read the way a hidraw node delivers one report, so the code under
// test runs exactly as it does against hardware. The device carries a
// feature table, a name, firmware, DPI and report rate, and an onboard
// profile memory that can be read and written, plus switches that reproduce
// what real devices do wrong: answer busy, send another program's replies
// first, or stop answering.
//
// The idea follows logirgb's socketpair receiver test (MIT, copyright 2026
// Maurits van der Schee) and omalogi's FakeG502x (MIT OR Apache-2.0,
// copyright 2026 elberacasa).
package fakedev

import (
	"net"
	"slices"
	"sync"

	"github.com/karamble/logimarchy/hidraw"
)

// HID++ 2.0 error codes the fake sends.
const (
	errInvalidArgument = 0x02
	errInvalidFeature  = 0x06
	errInvalidFunction = 0x07
	errNotAllowed      = 0x05
	errBusy            = 0x08
	errHardware        = 0x04
)

// Device is the emulated device. Set its fields before calling Serve; read
// them back after Close.
type Device struct {
	Index    byte
	Reports  hidraw.Reports
	Protocol [2]byte
	Name     string
	Kind     byte
	UnitID   [4]byte
	ModelID  [6]byte
	// Firmware entities as their 9-byte replies.
	Firmware [][]byte
	// Features in index order. Index 0 is the root and is implied.
	Features []uint16

	// Adjustable DPI.
	DPIList    []byte // the reply of 0x2201 function 1 after the sensor byte
	DPI        uint16
	DefaultDPI uint16
	// Report rate.
	RateList byte
	Rate     byte

	// Color LED effects: one entry per zone.
	Zones []Zone
	// ZoneEffects records the last effect set on each zone: index, the ten
	// parameter bytes, and the persist flag.
	ZoneEffects map[int][]byte
	// gameKeys are the usages the game lock disables.
	gameKeys map[byte]bool
	// SWControl is the 0x8071 software control flags and event flags the
	// host set; a cluster effect is refused until the host owns the
	// clusters, as the specification and a G515 have it.
	SWControl [2]byte
	// Brightness is the 0x8040 range and value: minimum, maximum, current.
	Brightness [3]uint16

	// Onboard profiles.
	Description    []byte
	Mode           byte
	CurrentProfile byte
	DPIIndex       byte
	SectorSize     int
	Sectors        map[uint16][]byte

	// loaded is the active profile as the firmware loaded it when it last
	// switched to it. Rewriting the sector does not change what the sensor
	// runs at until the firmware switches again.
	loaded []byte

	// WriteEndError answers the end of a write with a hardware error and keeps
	// the bytes all the same, as some firmware does.
	WriteEndError bool
	// CorruptWrites stores the next writes with one byte flipped.
	CorruptWrites int
	// CorruptOnce flips a byte in the first write to each sector it names.
	CorruptOnce map[uint16]bool
	// Writes counts the sectors written.
	Writes      int
	writing     bool
	writeSector uint16
	writeLen    int
	writeBuf    []byte

	// Spying is true while the button spy runs.
	Spying bool

	// PerKey holds the key ids of each per-key type; KeyColors the colours
	// set and shown. Pending holds colours set but not yet flushed.
	PerKey map[uint16][]byte
	// PerKeyPhantom adds to the key count a type reports, as the G Pro
	// reports 105 keys and lists 94.
	PerKeyPhantom map[uint16]int
	KeyColors     map[[2]int][3]byte
	pending       map[[2]int][3]byte
	Flushes       int
	// ZonesV2 are the 0x8081 zones the keyboard lists; ZoneColors what
	// each was set to, which shows once a frame is ended, counted in
	// FramesV2.
	ZonesV2    []byte
	ZoneColors map[byte][3]byte
	FramesV2   int

	// Busy answers every BusyEvery-th request with the busy error.
	BusyEvery int
	// Noise sends a reply carrying another software id before every answer.
	Noise bool
	// Silent stops answering altogether.
	Silent bool

	mu    sync.Mutex
	calls int
	conn  net.Conn
	done  chan struct{}
	// Log records every request, as feature id and function.
	Log []Call
}

// Zone is one 0x8070 lighting zone: where it is and the effect ids it offers.
type Zone struct {
	Location uint16
	Effects  []uint16
}

// Call is one request the fake received.
type Call struct {
	Feature  uint16
	Function byte
	Params   []byte
	// Size is the length of the report the request arrived in.
	Size int
}

// Pipe starts the device and returns the other end, a transport for
// hidpp.New. Close it, or call Close on the device, to stop.
func (f *Device) Pipe() net.Conn {
	client, server := net.Pipe()
	f.conn = server
	f.done = make(chan struct{})
	go f.serve(server)
	return client
}

// Close stops the device and waits for it.
func (f *Device) Close() {
	if f.conn != nil {
		f.conn.Close()
		<-f.done
	}
}

// Send writes an unsolicited report, as a device sends a notification.
func (f *Device) Send(report []byte) error {
	_, err := f.conn.Write(report)
	return err
}

func (f *Device) serve(conn net.Conn) {
	defer close(f.done)
	buf := make([]byte, 64)
	for {
		n, err := conn.Read(buf)
		if err != nil {
			return
		}
		req := append([]byte(nil), buf[:n]...)
		if len(req) < 4 {
			continue
		}
		replies := f.answer(req)
		for _, r := range replies {
			if _, err := conn.Write(r); err != nil {
				return
			}
		}
	}
}

func (f *Device) answer(req []byte) [][]byte {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.Silent {
		return nil
	}
	idx, fnsw := req[2], req[3]
	fn := fnsw >> 4
	params := req[4:]
	feature, ok := f.featureAt(idx)

	f.calls++
	f.Log = append(f.Log, Call{Feature: feature, Function: fn, Params: append([]byte(nil), params...), Size: len(req)})

	var out [][]byte
	if f.Noise {
		// Another program asking the same feature with its own software id.
		other := (fnsw & 0xF0) | ((fnsw + 1) & 0x0F)
		if other&0x0F == 0 {
			other++
		}
		out = append(out, f.reply(idx, other, []byte{0xEE, 0xEE, 0xEE}))
	}
	if f.BusyEvery > 0 && f.calls%f.BusyEvery == 0 {
		return append(out, f.errorReply(idx, fnsw, errBusy))
	}
	if !ok {
		return append(out, f.errorReply(idx, fnsw, errInvalidFeature))
	}
	data, code := f.handle(feature, fn, params)
	if code != 0 {
		return append(out, f.errorReply(idx, fnsw, code))
	}
	return append(out, f.reply(idx, fnsw, data))
}

func (f *Device) featureAt(idx byte) (uint16, bool) {
	if idx == 0 {
		return 0x0000, true
	}
	if int(idx) > len(f.Features) {
		return 0, false
	}
	return f.Features[idx-1], true
}

func (f *Device) indexOf(feature uint16) byte {
	if feature == 0 {
		return 0
	}
	for i, id := range f.Features {
		if id == feature {
			return byte(i + 1)
		}
	}
	return 0
}

// reply builds a long report, which is how devices answer, or the 64-byte
// report when the answer does not fit one, as a keyboard answers a key
// colour readback.
func (f *Device) reply(idx, fnsw byte, data []byte) []byte {
	r := make([]byte, 20)
	r[0] = hidraw.ReportLong
	if len(data) > 16 {
		r = make([]byte, 64)
		r[0] = hidraw.ReportVeryLong
	}
	r[1] = f.Index
	r[2] = idx
	r[3] = fnsw
	copy(r[4:], data)
	return r
}

func (f *Device) errorReply(idx, fnsw, code byte) []byte {
	r := make([]byte, 20)
	r[0] = hidraw.ReportLong
	r[1] = f.Index
	r[2] = 0xFF
	r[3] = idx
	r[4] = fnsw
	r[5] = code
	return r
}

func (f *Device) handle(feature uint16, fn byte, p []byte) ([]byte, byte) {
	arg := func(i int) byte {
		if i < len(p) {
			return p[i]
		}
		return 0
	}
	switch feature {
	case 0x0000:
		switch fn {
		case 0:
			return []byte{f.indexOf(uint16(arg(0))<<8 | uint16(arg(1))), 0, 0}, 0
		case 1:
			return []byte{f.Protocol[0], f.Protocol[1], arg(2)}, 0
		}
	case 0x0001:
		switch fn {
		case 0:
			return []byte{byte(len(f.Features))}, 0
		case 1:
			i := int(arg(0))
			if i < 1 || i > len(f.Features) {
				return nil, errInvalidArgument
			}
			id := f.Features[i-1]
			return []byte{byte(id >> 8), byte(id), 0, 0}, 0
		}
	case 0x0003:
		switch fn {
		case 0:
			d := []byte{byte(len(f.Firmware))}
			d = append(d, f.UnitID[:]...)
			d = append(d, 0, 0)
			d = append(d, f.ModelID[:]...)
			return d, 0
		case 1:
			i := int(arg(0))
			if i >= len(f.Firmware) {
				return nil, errInvalidArgument
			}
			return f.Firmware[i], 0
		}
	case 0x0005:
		switch fn {
		case 0:
			return []byte{byte(len(f.Name))}, 0
		case 1:
			off := int(arg(0))
			if off > len(f.Name) {
				return nil, errInvalidArgument
			}
			return []byte(f.Name[off:min(off+16, len(f.Name))]), 0
		case 2:
			return []byte{f.Kind}, 0
		}
	case 0x2201:
		switch fn {
		case 0:
			return []byte{1}, 0
		case 1:
			return append([]byte{0}, f.DPIList...), 0
		case 2:
			dpi := f.liveDPI()
			return []byte{0, byte(dpi >> 8), byte(dpi), byte(f.DefaultDPI >> 8), byte(f.DefaultDPI)}, 0
		}
	case 0x8060:
		switch fn {
		case 0:
			return []byte{f.RateList}, 0
		case 1:
			return []byte{f.Rate}, 0
		}
	case 0x8070:
		switch fn {
		case 0:
			return []byte{byte(len(f.Zones)), 0, 0, 0, 0}, 0
		case 1:
			z := int(arg(0))
			if z >= len(f.Zones) {
				return nil, errInvalidArgument
			}
			zone := f.Zones[z]
			return []byte{byte(z), byte(zone.Location >> 8), byte(zone.Location), byte(len(zone.Effects))}, 0
		case 2:
			z, e := int(arg(0)), int(arg(1))
			if z >= len(f.Zones) || e >= len(f.Zones[z].Effects) {
				return nil, errInvalidArgument
			}
			id := f.Zones[z].Effects[e]
			return []byte{byte(z), byte(e), byte(id >> 8), byte(id), 0, 0, 0, 0}, 0
		case 3:
			z, e := int(arg(0)), int(arg(1))
			if z >= len(f.Zones) || e >= len(f.Zones[z].Effects) || len(p) < 13 {
				return nil, errInvalidArgument
			}
			if f.ZoneEffects == nil {
				f.ZoneEffects = map[int][]byte{}
			}
			f.ZoneEffects[z] = append([]byte{byte(e)}, p[2:13]...)
			return nil, 0
		}
	case 0x8071:
		return f.rgbEffects(fn, p)
	case 0x8081:
		return f.perKeyV2(fn, p)
	case 0x8040:
		switch fn {
		case 0:
			lo, hi := f.Brightness[0], f.Brightness[1]
			return []byte{byte(hi >> 8), byte(hi), 5, 0x03, byte(lo >> 8), byte(lo), 0}, 0
		case 1:
			return []byte{byte(f.Brightness[2] >> 8), byte(f.Brightness[2])}, 0
		case 2:
			v := uint16(arg(0))<<8 | uint16(arg(1))
			if v < f.Brightness[0] || v > f.Brightness[1] {
				return nil, errInvalidArgument
			}
			f.Brightness[2] = v
			return nil, 0
		}
	case 0x8100:
		return f.onboard(fn, p)
	case 0x4522:
		// Disable keys by usage: the keys the game lock disables.
		if f.gameKeys == nil {
			f.gameKeys = map[byte]bool{}
		}
		switch fn {
		case 0:
			return []byte{255}, 0
		case 1, 2:
			for _, u := range p {
				if u == 0 {
					break
				}
				if fn == 1 {
					f.gameKeys[u] = true
				} else {
					delete(f.gameKeys, u)
				}
			}
			return nil, 0
		case 3:
			clear(f.gameKeys)
			return nil, 0
		}
	case 0x8080:
		return f.perKey(fn, p)
	case 0x8110:
		switch fn {
		case 0:
			return []byte{11}, 0
		case 1:
			f.Spying = true
			return nil, 0
		case 2:
			f.Spying = false
			return nil, 0
		}
	}
	return nil, errInvalidFunction
}

func (f *Device) onboard(fn byte, p []byte) ([]byte, byte) {
	switch fn {
	case 0:
		return f.Description, 0
	case 1:
		if len(p) < 1 || (p[0] != 1 && p[0] != 2) {
			return nil, errInvalidArgument
		}
		f.Mode = p[0]
		if f.Mode == 1 {
			f.load()
		}
		return nil, 0
	case 2:
		return []byte{f.Mode}, 0
	case 3:
		// Selecting a profile works in onboard mode, for a profile that
		// exists and the directory has switched on: the G502 HERO refuses a
		// profile that is off with invalid argument.
		if len(p) < 2 || f.Mode != 1 || p[1] == 0 || f.Sectors[uint16(p[1])] == nil || !f.enabled(uint16(p[1])) {
			return nil, errInvalidArgument
		}
		// A switch to another profile starts on its default slot; selecting
		// the active one again reloads it and keeps the slot, as the G502
		// HERO does.
		again := f.CurrentProfile == p[1]
		f.CurrentProfile = p[1]
		f.load()
		if !again {
			f.DPIIndex = f.loaded[1]
		}
		return nil, 0
	case 4:
		return []byte{0, f.CurrentProfile}, 0
	case 5:
		if len(p) < 4 {
			return nil, errInvalidArgument
		}
		sector := uint16(p[0])<<8 | uint16(p[1])
		off := int(p[2])<<8 | int(p[3])
		data, ok := f.Sectors[sector]
		// The firmware refuses a read that would run past the sector.
		if !ok || off+16 > f.SectorSize || off+16 > len(data) {
			return nil, errInvalidArgument
		}
		return data[off : off+16], 0
	case 6:
		if len(p) < 6 {
			return nil, errInvalidArgument
		}
		sector := uint16(p[0])<<8 | uint16(p[1])
		length := int(p[4])<<8 | int(p[5])
		// The firmware refuses its factory sectors.
		if sector >= 0x0100 || length != f.SectorSize {
			return nil, errInvalidArgument
		}
		f.writing, f.writeSector, f.writeLen, f.writeBuf = true, sector, length, nil
		return nil, 0
	case 7:
		if !f.writing || len(p) < 16 {
			return nil, errInvalidArgument
		}
		f.writeBuf = append(f.writeBuf, p[:16]...)
		return nil, 0
	case 8:
		if !f.writing || len(f.writeBuf) < f.writeLen {
			return nil, errInvalidArgument
		}
		data := append([]byte(nil), f.writeBuf[:f.writeLen]...)
		if f.CorruptWrites > 0 {
			f.CorruptWrites--
			data[f.writeLen/2] ^= 0x5A
		} else if f.CorruptOnce[f.writeSector] {
			delete(f.CorruptOnce, f.writeSector)
			data[f.writeLen/2] ^= 0x5A
		}
		f.Sectors[f.writeSector] = data
		f.writing = false
		f.Writes++
		if f.WriteEndError {
			return nil, errHardware
		}
		return nil, 0
	case 0x0B:
		return []byte{f.DPIIndex}, 0
	case 0x0C:
		if len(p) < 1 || p[0] > 4 || f.Mode != 1 {
			return nil, errInvalidArgument
		}
		f.DPIIndex = p[0]
		return nil, 0
	}
	return nil, errInvalidFunction
}

func (f *Device) perKey(fn byte, p []byte) ([]byte, byte) {
	arg16 := func(i int) int {
		if i+1 < len(p) {
			return int(p[i])<<8 | int(p[i+1])
		}
		return 0
	}
	switch fn {
	case 0:
		var flags uint16
		maxKeys := 0
		for t, ids := range f.PerKey {
			flags |= t
			maxKeys = max(maxKeys, len(ids))
		}
		return []byte{byte(flags >> 8), byte(flags), 0, 0, byte(len(f.PerKey)), byte(maxKeys >> 8), byte(maxKeys)}, 0
	case 1:
		t := uint16(arg16(0))
		n := len(f.PerKey[t]) + f.PerKeyPhantom[t]
		return []byte{byte(n >> 8), byte(n), 0xFF, 0xFF, 0xFF}, 0
	case 2:
		t, start := uint16(arg16(0)), arg16(2)
		ids := f.PerKey[t]
		out := []byte{byte(t >> 8), byte(t), 0, 0}
		for i := start; i < len(ids) && i < start+14; i++ {
			c := f.KeyColors[[2]int{int(t), int(ids[i])}]
			out = append(out, ids[i], c[0], c[1], c[2])
		}
		for len(out) < 60 {
			out = append(out, 0)
		}
		return out, 0
	case 3:
		t, n := uint16(arg16(0)), arg16(2)
		if n > 14 || len(p) < 4+4*n {
			return nil, errInvalidArgument
		}
		if f.pending == nil {
			f.pending = map[[2]int][3]byte{}
		}
		for i := range n {
			e := p[4+4*i:]
			f.pending[[2]int{int(t), int(e[0])}] = [3]byte{e[1], e[2], e[3]}
		}
		return nil, 0
	case 5:
		if f.KeyColors == nil {
			f.KeyColors = map[[2]int][3]byte{}
		}
		for k, c := range f.pending {
			f.KeyColors[k] = c
		}
		f.pending = nil
		f.Flushes++
		return nil, 0
	}
	return nil, errInvalidFunction
}

// KeyColor returns the colour shown on key id of type t.
func (f *Device) KeyColor(t uint16, id byte) [3]byte {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.KeyColors[[2]int{int(t), int(id)}]
}

// FlushCount returns how many times the colours were shown.
func (f *Device) FlushCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.Flushes
}

// activeProfile returns the active profile's sector, or nil.
func (f *Device) activeProfile() []byte {
	return f.Sectors[uint16(f.CurrentProfile)]
}

// load takes a copy of the active profile, as the firmware does on a switch.
func (f *Device) load() {
	f.loaded = append([]byte(nil), f.activeProfile()...)
}

// liveDPI is what the sensor runs at: in onboard mode the loaded profile's
// DPI in the active slot, in host mode whatever was last set.
func (f *Device) liveDPI() uint16 {
	if f.loaded == nil {
		f.load()
	}
	if p := f.loaded; f.Mode == 1 && len(p) > 12 {
		i := int(f.DPIIndex)
		return uint16(p[3+2*i]) | uint16(p[4+2*i])<<8
	}
	return f.DPI
}

// Notify sends what the device sends on its own: a report from feature with
// software id 0, such as the DPI slot changing after a button press.
func (f *Device) Notify(feature uint16, fn byte, params ...byte) error {
	f.mu.Lock()
	idx := f.indexOf(feature)
	r := f.reply(idx, fn<<4, params)
	f.mu.Unlock()
	return f.Send(r)
}

// PressDPIButton steps the active DPI slot as a DPI button would, by delta
// slots among the ones in use, and notifies as the device does in onboard
// mode.
func (f *Device) PressDPIButton(delta int) error {
	f.mu.Lock()
	p := f.activeProfile()
	var used []int
	for i := range 5 {
		if v := int(p[3+2*i]) | int(p[4+2*i])<<8; v != 0 && v != 0xFFFF {
			used = append(used, i)
		}
	}
	at := 0
	for k, i := range used {
		if i == int(f.DPIIndex) {
			at = k
		}
	}
	at = max(0, min(len(used)-1, at+delta))
	f.DPIIndex = byte(used[at])
	mode, idx := f.Mode, f.DPIIndex
	f.mu.Unlock()
	if mode != 1 {
		return nil
	}
	return f.Notify(0x8100, 1, idx)
}

// PressButtons reports buttons, counted from 1, as down and then all up, as
// the button spy does while it runs. It reports nothing when the spy is off.
func (f *Device) PressButtons(buttons ...int) error {
	f.mu.Lock()
	spying := f.Spying
	f.mu.Unlock()
	if !spying {
		return nil
	}
	var bits uint16
	for _, b := range buttons {
		bits |= 1 << (b - 1)
	}
	if err := f.Notify(0x8110, 0, byte(bits>>8), byte(bits)); err != nil {
		return err
	}
	return f.Notify(0x8110, 0, 0, 0)
}

// SetDPIIndex moves the active DPI slot, as a test standing in for a button
// press it does not want notified.
func (f *Device) SetDPIIndex(i byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.DPIIndex = i
}

// State returns the active profile and DPI slot.
// enabled reports whether the directory has the profile in sector
// switched on. A memory without a directory has nothing switched off.
func (f *Device) enabled(sector uint16) bool {
	dir := f.Sectors[0]
	for i := 0; i+4 <= len(dir); i += 4 {
		if dir[i] == 0xFF && dir[i+1] == 0xFF {
			break
		}
		if uint16(dir[i])<<8|uint16(dir[i+1]) == sector {
			return dir[i+2] != 0
		}
	}
	return dir == nil
}

func (f *Device) State() (profile, slot byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.CurrentProfile, f.DPIIndex
}

// GameKeys returns the usages the game lock disables, sorted.
func (f *Device) GameKeys() []byte {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []byte
	for u := range f.gameKeys {
		out = append(out, u)
	}
	slices.Sort(out)
	return out
}

// ForgetGameKeys drops the game lock's keys, as a keyboard that lost power.
func (f *Device) ForgetGameKeys() {
	f.mu.Lock()
	defer f.mu.Unlock()
	clear(f.gameKeys)
}

// ZoneEffect returns what was last set on zone z: the effect index, the ten
// parameter bytes and the persist flag, or nil.
func (f *Device) ZoneEffect(z int) []byte {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]byte(nil), f.ZoneEffects[z]...)
}

// WriteCount returns how many sectors have been written.
func (f *Device) WriteCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.Writes
}

// Calls returns how many requests the fake has answered or refused.
func (f *Device) Calls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

// Requests returns a copy of the request log.
func (f *Device) Requests() []Call {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]Call(nil), f.Log...)
}

// rgbEffects answers 0x8071 over the same zones as 0x8070, which it calls
// clusters: getInfo for the device, a cluster or an effect, setting a
// cluster's effect once the host owns the clusters, and software control.
func (f *Device) rgbEffects(fn byte, p []byte) ([]byte, byte) {
	arg := func(i int) byte {
		if i < len(p) {
			return p[i]
		}
		return 0
	}
	switch fn {
	case 0:
		c, e := arg(0), arg(1)
		switch {
		case c == 0xFF && e == 0xFF:
			return []byte{0xFF, 0xFF, byte(len(f.Zones)), 0, 0x63, 0, 0x26, 0}, 0
		case int(c) >= len(f.Zones):
			return nil, errInvalidArgument
		case e == 0xFF:
			z := f.Zones[c]
			return []byte{c, 0xFF, byte(z.Location >> 8), byte(z.Location), byte(len(z.Effects)), 0, 0, 0}, 0
		case int(e) >= len(f.Zones[c].Effects):
			return nil, errInvalidArgument
		default:
			id := f.Zones[c].Effects[e]
			return []byte{c, e, byte(id >> 8), byte(id), 0, 0, 0, 0}, 0
		}
	case 1:
		c, e := int(arg(0)), int(arg(1))
		if f.SWControl[0]&0x01 == 0 {
			return nil, errNotAllowed
		}
		if c >= len(f.Zones) || e >= len(f.Zones[c].Effects) || len(p) < 13 {
			return nil, errInvalidArgument
		}
		if f.ZoneEffects == nil {
			f.ZoneEffects = map[int][]byte{}
		}
		f.ZoneEffects[c] = append([]byte{byte(e)}, p[2:13]...)
		return nil, 0
	case 5:
		if arg(0) == 0x01 {
			f.SWControl = [2]byte{arg(1), arg(2)}
		}
		return []byte{arg(0), f.SWControl[0], f.SWControl[1]}, 0
	}
	return nil, errInvalidFunction
}

// perKeyV2 answers 0x8081: the zone bitmap a page at a time, one colour on
// up to thirteen zones, and the end of a frame.
func (f *Device) perKeyV2(fn byte, p []byte) ([]byte, byte) {
	arg := func(i int) byte {
		if i < len(p) {
			return p[i]
		}
		return 0
	}
	switch fn {
	case 0:
		page := int(arg(1))
		if page > 2 {
			return nil, errInvalidArgument
		}
		out := make([]byte, 16)
		out[0], out[1] = arg(0), arg(1)
		for _, z := range f.ZonesV2 {
			if i := int(z) - page*112; i >= 0 && i < 112 {
				out[2+i/8] |= 1 << (i % 8)
			}
		}
		return out, 0
	case 6:
		if f.ZoneColors == nil {
			f.ZoneColors = map[byte][3]byte{}
		}
		c := [3]byte{arg(0), arg(1), arg(2)}
		for i := 3; i < len(p) && i < 16; i++ {
			if z := p[i]; z != 0 {
				if !slices.Contains(f.ZonesV2, z) {
					return nil, errInvalidArgument
				}
				f.ZoneColors[z] = c
			}
		}
		return []byte{c[0], c[1], c[2], arg(3)}, 0
	case 7:
		f.FramesV2++
		return nil, 0
	}
	return nil, errInvalidFunction
}
