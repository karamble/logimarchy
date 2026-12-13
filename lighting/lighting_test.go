package lighting

import (
	"encoding/hex"
	"testing"
)

// The LED blocks G HUB wrote into the development machine's G502 HERO,
// which the encoder must reproduce byte for byte.
func TestBlocksMatchWhatGHUBWrote(t *testing.T) {
	for _, tc := range []struct {
		e    Effect
		want string
	}{
		{Effect{Name: "static", Color: "#ffdc00"}, "01ffdc0000000000000000"},
		{Effect{Name: "static", Color: "ffffff"}, "01ffffff00000000000000"},
		{Effect{Name: "static", Color: "#8000ff"}, "018000ff00000000000000"},
		{Effect{Name: "breathe", Color: "#00dcff", PeriodMs: 8000}, "0a00dcff1f400000000000"},
		{Effect{Name: "cycle", PeriodMs: 8000}, "0300000000001f40640000"},
	} {
		b, err := tc.e.Block()
		if err != nil {
			t.Fatalf("%+v: %v", tc.e, err)
		}
		if got := hex.EncodeToString(b[:]); got != tc.want {
			t.Errorf("%+v: %s, want %s", tc.e, got, tc.want)
		}
	}
}

func TestParamsAndValidation(t *testing.T) {
	p, err := Effect{Name: "static", Color: "#ff00ff"}.Params()
	if err != nil || hex.EncodeToString(p[:]) != "ff00ff02000000000000" {
		t.Errorf("static: % x %v", p, err)
	}
	for _, bad := range []Effect{{Name: "static"}, {Name: "static", Color: "#ff00"}, {Name: "disco"}} {
		if _, err := bad.Params(); err == nil {
			t.Errorf("%+v was accepted", bad)
		}
	}
}

func TestClosest(t *testing.T) {
	logo := Zone{Index: 1, Effects: []uint16{EffectOff, EffectStatic, EffectBreathe, EffectCycle}}
	if got := Closest(logo, Effect{Name: "wave", PeriodMs: 3000}); got.Name != "cycle" {
		t.Errorf("wave on a logo became %q", got.Name)
	}
	if got := Closest(logo, Effect{Name: "breathe", Color: "#00ff00"}); got.Name != "breathe" {
		t.Errorf("breathe became %q", got.Name)
	}
	bare := Zone{Effects: []uint16{EffectOff, EffectStatic}}
	if got := Closest(bare, Effect{Name: "breathe", Color: "#00ff00"}); got.Name != "static" || got.Color != "#00ff00" {
		t.Errorf("breathe on a static-only zone became %+v", got)
	}
}

// The wave's period goes out in milliseconds, split around the direction
// and intensity: the bytes the G Pro animated a wave with, one pass every
// four seconds. A period sent in tenths of a second, as before, asked for
// 25 passes a second, which the keys showed as a still gradient.
func TestWaveParams(t *testing.T) {
	got, err := Effect{Name: "wave"}.Params()
	if err != nil {
		t.Fatal(err)
	}
	want := [10]byte{6: 0xA0, 7: 1, 8: 100, 9: 0x0F}
	if got != want {
		t.Errorf("wave params % x, want % x", got, want)
	}
	slow, _ := Effect{Name: "wave", PeriodMs: 10000}.Params()
	if slow[9] != 0x27 || slow[6] != 0x10 {
		t.Errorf("a 10 s wave is % x", slow)
	}
}

// A wave travels the way it is asked, with the byte the G Pro drew each
// direction with; one it does not draw is refused.
func TestWaveDirections(t *testing.T) {
	for dir, want := range map[string]byte{"": 1, "right": 1, "left": 6, "up": 7, "down": 2, "center-out": 3, "center-in": 8} {
		b, err := Effect{Name: "wave", Direction: dir}.Params()
		if err != nil || b[7] != want {
			t.Errorf("direction %q: byte %d, %v; want %d", dir, b[7], err, want)
		}
	}
	if _, err := (Effect{Name: "wave", Direction: "in"}).Params(); err == nil {
		t.Error("a direction the keyboard refuses was encoded")
	}
}

// Starlight carries two colours, the base and the second.
func TestStarlightParams(t *testing.T) {
	b, err := Effect{Name: "starlight", Color: "#8000ff", Color2: "#00e0ff"}.Params()
	if err != nil {
		t.Fatal(err)
	}
	if want := [10]byte{0x80, 0x00, 0xFF, 0x00, 0xE0, 0xFF}; b != want {
		t.Errorf("starlight params % x, want % x", b, want)
	}
	if b, _ := (Effect{Name: "starlight", Color: "#102030"}).Params(); b[3] != 0xFF || b[5] != 0xFF {
		t.Errorf("a missing second colour should be white: % x", b)
	}
	if _, err := (Effect{Name: "starlight", Color: "#102030", Color2: "nope"}).Params(); err == nil {
		t.Error("a second colour that is not one was taken")
	}
	logo := Zone{Index: 1, Effects: []uint16{EffectOff, EffectStatic, EffectBreathe, EffectCycle}}
	if got := Closest(logo, Effect{Name: "starlight", Color: "#102030"}); got.Name != "static" || got.Color != "#102030" {
		t.Errorf("starlight on a logo became %+v", got)
	}
}
