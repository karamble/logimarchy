package onboard

import (
	"bytes"
	"slices"
	"testing"
)

// The program the G502 SE HERO typed "hello" from, as written on the
// hardware: each letter pressed and let go, then the end.
var helloProgram = []byte{
	0x43, 0x00, 0x0b, 0x44, 0x00, 0x0b, 0x43, 0x00, 0x08, 0x44, 0x00, 0x08,
	0x43, 0x00, 0x0f, 0x44, 0x00, 0x0f, 0x43, 0x00, 0x0f, 0x44, 0x00, 0x0f,
	0x43, 0x00, 0x12, 0x44, 0x00, 0x12, 0xff,
}

func tap(usages ...byte) []MacroStep {
	var out []MacroStep
	for _, u := range usages {
		out = append(out, MacroStep{Kind: "down", Usage: u}, MacroStep{Kind: "up", Usage: u})
	}
	return out
}

func TestEncodeMacroAsTheMousePlayedIt(t *testing.T) {
	got, err := EncodeMacro(tap(0x0b, 0x08, 0x0f, 0x0f, 0x12))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, helloProgram) {
		t.Errorf("program % x\nwant    % x", got, helloProgram)
	}
	back, err := DecodeMacro(got)
	if err != nil || !slices.Equal(back, tap(0x0b, 0x08, 0x0f, 0x0f, 0x12)) {
		t.Errorf("decoded %v, %v", back, err)
	}
}

func TestEncodeMacroModifiersAndPauses(t *testing.T) {
	steps := []MacroStep{
		{Kind: "down", Modifiers: 0x01},
		{Kind: "down", Usage: 0x06}, {Kind: "up", Usage: 0x06},
		{Kind: "up", Modifiers: 0x01},
		{Kind: "wait", WaitMs: 70000},
	}
	got, err := EncodeMacro(steps)
	if err != nil {
		t.Fatal(err)
	}
	want := []byte{0x43, 0x01, 0x00, 0x43, 0x00, 0x06, 0x44, 0x00, 0x06, 0x44, 0x01, 0x00,
		0x40, 0xff, 0xff, 0x40, 0x11, 0x71, 0xff}
	if !bytes.Equal(got, want) {
		t.Errorf("program % x\nwant    % x", got, want)
	}
	for _, bad := range [][]MacroStep{{{Kind: "down"}}, {{Kind: "wait", WaitMs: -1}}, {{Kind: "jump"}}} {
		if _, err := EncodeMacro(bad); err == nil {
			t.Errorf("%v encoded", bad)
		}
	}
}

func TestDecodeMacroRefusesWhatItDoesNotKnow(t *testing.T) {
	for name, b := range map[string][]byte{
		"no end":        {0x43, 0x00, 0x04},
		"broken off":    {0x43, 0x00},
		"unknown op":    {0x60, 0x00, 0x06, 0xff},
		"a profile":     {0x01, 0x00, 0x08, 0x00},
		"zeros, no end": make([]byte, 16),
	} {
		if _, err := DecodeMacro(b); err == nil {
			t.Errorf("%s decoded", name)
		}
	}
	if steps, err := DecodeMacro([]byte{0x00, 0x00, 0xff, 0x43}); err != nil || len(steps) != 0 {
		t.Errorf("no-ops then the end: %v, %v", steps, err)
	}
}

func TestMacroSectorAndBinding(t *testing.T) {
	s, err := MacroSector(helloProgram, 256)
	if err != nil {
		t.Fatal(err)
	}
	if len(s) != 256 || !Valid(s) || !bytes.Equal(s[:len(helloProgram)], helloProgram) || s[len(helloProgram)] != 0 {
		t.Errorf("sector % x", s[:40])
	}
	if _, err := MacroSector(make([]byte, 255), 256); err == nil {
		t.Error("a program past the checksum fitted")
	}
	if raw, err := MacroBinding(6); err != nil || raw != [4]byte{0x00, 0x06, 0x00, 0x00} {
		t.Errorf("binding % x, %v", raw, err)
	}
	if _, err := MacroBinding(0x100); err == nil {
		t.Error("a sector past one byte was bound")
	}
	b := ParseBinding([]byte{0x00, 0x06, 0x00, 0x00})
	if sector, off, ok := b.MacroAt(); !ok || sector != 6 || off != 0 || b.Kind != "macro" {
		t.Errorf("binding reads %v %d %d %v", b, sector, off, ok)
	}
}

func TestMacroSectorsTakeOnlyWhatIsSpare(t *testing.T) {
	desc := Description{ProfileCount: 5, SectorCount: 10, SectorSize: 256, ButtonCount: 11}
	entries := []DirectoryEntry{{Sector: 1, Enabled: true}, {Sector: 2}}
	stored, _ := MacroSector(helloProgram, 256)
	other, _ := MacroSector(helloProgram, 256)
	junk := bytes.Repeat([]byte{0x5a}, 256)
	sectors := map[uint16][]byte{
		1: make([]byte, 256), 2: make([]byte, 256),
		6: stored,            // played by profile 1, button 9
		7: make([]byte, 256), // never used
		8: junk,              // something this program does not read
		9: other,             // a macro no button plays any more
	}
	bound := ParseBinding([]byte{0x00, 0x06, 0x00, 0x00})
	profiles := []Profile{{Sector: 1, Buttons: []Binding{bound}}}
	if got := MacroSectors(desc, entries, profiles, sectors, 0); !slices.Equal(got, []uint16{7, 9}) {
		t.Errorf("spare %v, want 7 and 9", got)
	}
	// Storing on the button that plays sector 6 rewrites it in place.
	if got := MacroSectors(desc, entries, profiles, sectors, 6); !slices.Equal(got, []uint16{6, 7, 9}) {
		t.Errorf("spare when rebinding %v", got)
	}
	// Unless another button plays it too.
	profiles[0].GShift = []Binding{bound}
	if got := MacroSectors(desc, entries, profiles, sectors, 6); !slices.Equal(got, []uint16{7, 9}) {
		t.Errorf("spare when another button shares it %v", got)
	}
}

func TestBindMacroKeepsALeftClick(t *testing.T) {
	sector := make([]byte, 256)
	copy(sector[offButtons:], []byte{0x80, 0x01, 0x00, 0x01, 0x80, 0x01, 0x00, 0x02})
	Seal(sector)
	out, err := BindMacro(sector, false, 1, 6, Limits{Buttons: 11})
	if err != nil {
		t.Fatal(err)
	}
	if !Valid(out) || !bytes.Equal(out[offButtons+4:offButtons+8], []byte{0x00, 0x06, 0x00, 0x00}) {
		t.Errorf("button 2 % x", out[offButtons+4:offButtons+8])
	}
	if got := Changed(sector, out); len(got) > 6 {
		t.Errorf("changed %v", got)
	}
	if _, err := BindMacro(sector, false, 0, 6, Limits{Buttons: 11}); err == nil {
		t.Error("the only left click was bound to a macro")
	}
	if _, err := BindMacro(sector, true, 0, 6, Limits{Buttons: 11}); err != nil {
		t.Errorf("the G-Shift layer's button 1: %v", err)
	}
	if _, err := BindMacro(sector, false, 11, 6, Limits{Buttons: 11}); err == nil {
		t.Error("button 12 of 11 was bound")
	}
}
