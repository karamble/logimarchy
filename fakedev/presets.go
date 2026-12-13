package fakedev

import (
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"strconv"

	"github.com/karamble/logimarchy/hidraw"
)

// asFound is a G502 SE HERO's onboard memory as read from the development
// machine, without its unit id: what G HUB left behind after being used on
// Windows.
//
//go:embed testdata/c08b-as-found.json
var asFound []byte

type capture struct {
	DescriptionRaw string            `json:"descriptionRaw"`
	Mode           byte              `json:"mode"`
	CurrentProfile byte              `json:"currentProfile"`
	DPIIndex       byte              `json:"dpiIndex"`
	DPI            uint16            `json:"dpi"`
	DefaultDPI     uint16            `json:"defaultDpi"`
	Sectors        map[string]string `json:"sectors"`
}

func loadCapture() capture {
	var c capture
	if err := json.Unmarshal(asFound, &c); err != nil {
		panic("fakedev: the c08b capture does not parse: " + err.Error())
	}
	return c
}

func mustHex(s string) []byte {
	b, err := hex.DecodeString(s)
	if err != nil {
		panic("fakedev: bad hex in the c08b capture: " + err.Error())
	}
	return b
}

// heroBase is everything about a G502 SE HERO that does not depend on what
// was stored on it. The feature table, protocol and firmware are the ones
// the development machine's mouse reports, which match Solaar's dump of the
// same firmware.
func heroBase() *Device {
	c := loadCapture()
	return &Device{
		Index:    0xFF,
		Reports:  hidraw.Reports{Short: true, Long: true},
		Protocol: [2]byte{4, 2},
		Name:     "G502 HERO Gaming Mouse",
		Kind:     3,
		UnitID:   [4]byte{0x01, 0x02, 0x03, 0x04},
		ModelID:  [6]byte{0xC0, 0x8B, 0, 0, 0, 0},
		Firmware: [][]byte{
			{0x00, 'U', '1', ' ', 0x27, 0x03, 0x00, 0x10, 0x01},
			{0x01, 'B', 'O', 'T', 0x81, 0x00, 0x00, 0x02, 0x00},
		},
		Features: []uint16{
			0x0001, 0x8070, 0x0003, 0x0005, 0x1300, 0x18A1, 0x1E00, 0x1E22,
			0x1EB0, 0x2201, 0x8060, 0x8100, 0x8110, 0x00C2, 0x1801, 0x1802,
			0x1806, 0x18B1,
		},
		// 100 to 25600 in steps of 50, encoded as a range: start, 0xE000|step, end.
		DPIList:  []byte{0x00, 0x64, 0xE0, 0x32, 0x64, 0x00},
		RateList: 0x8B, // 1, 2, 4 and 8 ms
		Rate:     1,
		// Off, fixed, breathing and cycle on both zones.
		Zones: []Zone{
			{Location: 1, Effects: []uint16{0x0000, 0x0001, 0x000A, 0x0003}},
			{Location: 2, Effects: []uint16{0x0000, 0x0001, 0x000A, 0x0003}},
		},
		// Memory model 1, profile format 2, macro format 1, 5 profiles, 5 in
		// ROM, 11 buttons, 16 sectors of 256 bytes.
		Description: mustHex(c.DescriptionRaw),
		SectorSize:  256,
		Sectors:     map[uint16][]byte{},
	}
}

// G502HeroAsFound is the development machine's G502 SE HERO exactly as it
// was found: onboard mode, five profiles written by G HUB, profile 4 active
// with a single DPI step, which is why its DPI buttons appeared to do
// nothing. The settings its owner made in G HUB were never stored on it.
func G502HeroAsFound() *Device {
	c := loadCapture()
	d := heroBase()
	d.Mode = c.Mode
	d.CurrentProfile = c.CurrentProfile
	d.DPIIndex = c.DPIIndex
	d.DPI, d.DefaultDPI = c.DPI, c.DefaultDPI
	for k, v := range c.Sectors {
		s, err := strconv.ParseUint(k, 16, 16)
		if err != nil {
			panic("fakedev: bad sector key in the c08b capture: " + k)
		}
		d.Sectors[uint16(s)] = mustHex(v)
	}
	return d
}

// G502Hero is the same mouse as one that was never set up: host mode, a
// profile directory and user sectors that were never written, and the same
// factory profiles in ROM.
func G502Hero() *Device {
	d := G502HeroAsFound()
	d.Mode = 2
	d.CurrentProfile = 1
	d.DPIIndex = 1
	d.DPI, d.DefaultDPI = 1600, 1600
	blank := make([]byte, 256)
	for i := range blank {
		blank[i] = 0xFF
	}
	for s := uint16(0); s < 16; s++ {
		d.Sectors[s] = append([]byte(nil), blank...)
	}
	return d
}

// Seal writes the checksum into the last two bytes of a sector, for tests
// that build or damage one.
func Seal(p []byte) {
	crc := crc16(p[:len(p)-2])
	p[len(p)-2] = byte(crc >> 8)
	p[len(p)-1] = byte(crc)
}

// crc16 is CRC-16/CCITT-FALSE, the checksum on every user sector.
func crc16(b []byte) uint16 {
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

// RGBKeyboard is a newer keyboard, lit through 0x8071 and 0x8040 instead
// of 0x8070, answering as the G515 TKL (046d:c358) did in logirgb's
// hardware log: one cluster for the keys, with breathing and the colour
// cycle and wave in their saturation variants, a brightness from 0 to 100,
// and per-key colours through 0x8081. None was at hand; it stands in for
// one in the tests.
func RGBKeyboard() *Device {
	return &Device{
		Index:    0xFF,
		Reports:  hidraw.Reports{Long: true, VeryLong: true},
		Protocol: [2]byte{4, 2},
		Name:     "RGB Gaming Keyboard",
		Kind:     0,
		UnitID:   [4]byte{0x1A, 0x1B, 0x1C, 0x1D},
		ModelID:  [6]byte{0xC3, 0x58, 0, 0, 0, 0},
		Firmware: [][]byte{
			{0x00, 'U', '1', ' ', 0x01, 0x00, 0x00, 0x01, 0x01},
		},
		Features: []uint16{0x0001, 0x0003, 0x0005, 0x8071, 0x8040, 0x8081},
		Zones: []Zone{
			{Location: 1, Effects: []uint16{0x0000, 0x0001, 0x000A, 0x0015, 0x0016, 0x0017}},
		},
		Brightness: [3]uint16{0, 100, 100},
		ZonesV2:    rgbKeyboardZones(),
		Sectors:    map[uint16][]byte{},
	}
}

// rgbKeyboardZones are the zones the G515 TKL listed: 1 to 79, 97 to 111,
// among them four that light no key, and 254.
func rgbKeyboardZones() []byte {
	var z []byte
	for i := byte(1); i <= 79; i++ {
		z = append(z, i)
	}
	for i := byte(97); i <= 111; i++ {
		z = append(z, i)
	}
	return append(z, 254)
}

// GProKeyboard is the PRO Gaming Keyboard (046d:c339) as the development
// machine's answered the probe: long and 64-byte reports only, per-key
// lighting and zone effects, no onboard profiles.
func GProKeyboard() *Device {
	return &Device{
		Index:    0xFF,
		Reports:  hidraw.Reports{Long: true, VeryLong: true},
		Protocol: [2]byte{4, 2},
		Name:     "PRO Gaming Keyboard",
		Kind:     0,
		UnitID:   [4]byte{0x0A, 0x0B, 0x0C, 0x0D},
		ModelID:  [6]byte{0xC3, 0x39, 0, 0, 0, 0},
		Firmware: [][]byte{
			{0x00, 'U', '1', ' ', 0x13, 0x04, 0x00, 0x19, 0x01},
		},
		Features: []uint16{
			0x0001, 0x0003, 0x4522, 0x0005, 0x1E00, 0x4540, 0x1EB0, 0x8060,
			0x00C2, 0x1801, 0x1802, 0x8080, 0x8070, 0x1821, 0x1BC0, 0x1806, 0x40A2,
		},
		RateList: 0x8B,
		Rate:     1,
		Zones: []Zone{
			{Location: 1, Effects: []uint16{0x0000, 0x0001, 0x000A, 0x0003, 0x0004, 0x0005}},
			{Location: 2, Effects: []uint16{0x0000, 0x0001, 0x000A, 0x0003}},
		},
		Sectors: map[uint16][]byte{},
		// The key list the development machine's keyboard read back: every
		// key its controller can light, ANSI, ISO and international keys
		// alike, 94 ids under a count of 105.
		PerKey: map[uint16][]byte{
			0x0001: controllerKeys(),
			0x0010: {1},
			0x0040: {1, 2, 3, 4},
		},
		PerKeyPhantom: map[uint16]int{0x0001: 11},
	}
}

func controllerKeys() []byte {
	var ids []byte
	for u := byte(0x04); u <= 0x52; u++ {
		ids = append(ids, u)
	}
	ids = append(ids, 0x64, 0x65, 0x87, 0x88, 0x89, 0x8A, 0x8B)
	for u := byte(0xE0); u <= 0xE7; u++ {
		ids = append(ids, u)
	}
	return ids
}
