package xkb

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var testRoots = []string{filepath.Join("..", "testdata", "xkb")}

// Linux key codes the tests look at.
const (
	kTLDE = 41
	kAE01 = 2
	kAE02 = 3
	kAE11 = 12
	kAE12 = 13
	kAD01 = 16
	kAD06 = 21
	kAD11 = 26
	kAD12 = 27
	kAC01 = 30
	kAC10 = 39
	kAB01 = 44
	kLSGT = 86
)

func load(t *testing.T, roots []string, n Names) *Keymap {
	t.Helper()
	km, err := Load(roots, n)
	if err != nil {
		t.Fatal(err)
	}
	return km
}

func TestGerman(t *testing.T) {
	km := load(t, testRoots, Names{Layout: "de"})
	if km.Name != "de" || !km.Level3 {
		t.Errorf("name %q, level3 %v", km.Name, km.Level3)
	}
	for _, tc := range []struct {
		code  uint16
		level int
		want  Sym
	}{
		{kAD06, 0, Sym{Char: 'z'}}, // de's own
		{kAB01, 0, Sym{Char: 'y'}}, // de's own
		{kAD01, 2, Sym{Char: '@'}}, // from latin, under latin(type4)
		{kAE02, 1, Sym{Char: '"'}}, // type4 over latin, then de
		{kAE02, 2, Sym{Char: '²'}}, // de over type4
		{kAE11, 0, Sym{Char: 'ß'}}, // with a type and a fifth level
		{kAD12, 2, Sym{Char: '~'}}, // de over latin's dead tilde
		{kTLDE, 0, Sym{Char: '^', Dead: true, Spaced: '^'}},
		{kAE12, 0, Sym{Char: '´', Dead: true, Spaced: '\''}},
		{kLSGT, 2, Sym{Char: '|'}},
		{kAD11, 0, Sym{Char: 'ü'}},
	} {
		if got := km.Keys[tc.code][tc.level]; got != tc.want {
			t.Errorf("key %d level %d = %+v, want %+v", tc.code, tc.level+1, got, tc.want)
		}
	}
}

// A variant includes its parent and changes a few keys.
func TestVariant(t *testing.T) {
	km := load(t, testRoots, Names{Layout: "de", Variant: "nodeadkeys"})
	if km.Name != "de(nodeadkeys)" {
		t.Errorf("name %q", km.Name)
	}
	if got := km.Keys[kTLDE][0]; got != (Sym{Char: '^'}) {
		t.Errorf("^ is %+v, want a plain key", got)
	}
	if got := km.Keys[kAD06][0]; got != (Sym{Char: 'z'}) {
		t.Errorf("the parent's keys are kept: %+v", got)
	}
}

func TestAzerty(t *testing.T) {
	km := load(t, testRoots, Names{Layout: "fr"})
	if got := km.Keys[kAE01]; got[0].Char != '&' || got[1].Char != '1' {
		t.Errorf("1 is %+v, want & with 1 on Shift", got)
	}
	if km.Keys[kAD01][0].Char != 'a' || km.Keys[kAC01][0].Char != 'q' || km.Keys[kAC10][0].Char != 'm' {
		t.Error("AZERTY letters are not where AZERTY has them")
	}
}

func TestUSHasNoAltGr(t *testing.T) {
	km := load(t, testRoots, Names{Layout: "us"})
	if km.Level3 {
		t.Error("us basic has no AltGr")
	}
	intl := load(t, testRoots, Names{Layout: "us", Variant: "intl"})
	if !intl.Level3 {
		t.Error("us intl includes level3(ralt_switch)")
	}
	if got := intl.Keys[40][0]; !got.Dead || got.Char != '´' {
		t.Errorf("us intl's apostrophe key is %+v, want dead acute", got)
	}
}

func TestOptionsMoveAltGr(t *testing.T) {
	if km := load(t, testRoots, Names{Layout: "us", Options: "compose:caps,lv3:ralt_switch"}); !km.Level3 {
		t.Error("lv3:ralt_switch makes right Alt AltGr")
	}
	if km := load(t, testRoots, Names{Layout: "de", Options: "lv3:ralt_alt"}); km.Level3 {
		t.Error("lv3:ralt_alt keeps right Alt as Alt")
	}
}

func TestLoadErrors(t *testing.T) {
	for _, n := range []Names{
		{Layout: "xx"},
		{Layout: "de", Variant: "nope"},
		{Layout: "../de"},
		{Layout: "de", Variant: "a/b"},
		{Layout: ""},
	} {
		if _, err := Load(testRoots, n); err == nil {
			t.Errorf("Load(%+v) succeeded", n)
		}
	}
}

// A user's own layout, in the first root, wins over the system's.
func TestUserRootFirst(t *testing.T) {
	own := t.TempDir()
	os.MkdirAll(filepath.Join(own, "symbols"), 0o755)
	os.WriteFile(filepath.Join(own, "symbols", "de"), []byte(`default xkb_symbols "basic" { key <AD06> { [ x, X ] }; };`), 0o644)
	km := load(t, append([]string{own}, testRoots...), Names{Layout: "de"})
	if km.Keys[kAD06][0].Char != 'x' {
		t.Errorf("the system's de was read over the user's")
	}
}

// Includes that loop end in an error rather than a hang.
func TestIncludeLoop(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "symbols"), 0o755)
	os.WriteFile(filepath.Join(root, "symbols", "a"), []byte(`xkb_symbols "basic" { include "a" key <AD01> { [ q ] }; };`), 0o644)
	if _, err := Load([]string{root}, Names{Layout: "a"}); err == nil || !strings.Contains(err.Error(), "nest") {
		t.Errorf("Load = %v, want an error about nesting", err)
	}
}

func TestSymbol(t *testing.T) {
	for tok, want := range map[string]Sym{
		"a":           {Char: 'a'},
		"1":           {Char: '1'},
		"udiaeresis":  {Char: 'ü'},
		"EuroSign":    {Char: '€'},
		"U1E9E":       {Char: 'ẞ'},
		"0x10020ac":   {Char: '€'},
		"0xe9":        {Char: 'é'},
		"0xff08":      {},
		"NoSymbol":    {},
		"VoidSymbol":  {},
		"{ a, b }":    {},
		"Cyrillic_ef": {Char: 'ф'},
		"dead_tilde":  {Char: '~', Dead: true, Spaced: '~'},
		"dead_hamza":  {}, // no spaced form here
		"Shift_L":     {},
	} {
		if got := symbol(tok); got != want {
			t.Errorf("symbol(%q) = %+v, want %+v", tok, got, want)
		}
	}
}

func TestParseName(t *testing.T) {
	for in, want := range map[string][2]string{"de": {"de", ""}, "de(nodeadkeys)": {"de", "nodeadkeys"}, " us(intl) ": {"us", "intl"}} {
		l, v, err := ParseName(in)
		if err != nil || l != want[0] || v != want[1] {
			t.Errorf("ParseName(%q) = %q %q %v", in, l, v, err)
		}
	}
	for _, bad := range []string{"", "de(", "de()", "a b", "de(x)y"} {
		if _, _, err := ParseName(bad); err == nil {
			t.Errorf("ParseName(%q) succeeded", bad)
		}
	}
}

// TestSystemLayouts reads layouts from this machine's XKB data, when it has
// any: German, French, Russian and the US international variant.
func TestSystemLayouts(t *testing.T) {
	roots := []string{"/usr/share/X11/xkb"}
	if _, err := os.Stat(filepath.Join(roots[0], "symbols", "de")); err != nil {
		t.Skip("no XKB data on this machine")
	}
	de := load(t, roots, Names{Layout: "de"})
	if de.Keys[kAD06][0].Char != 'z' || de.Keys[kAD01][2].Char != '@' || !de.Level3 || !de.Keys[kTLDE][0].Dead {
		t.Errorf("de: z %q, @ %q, level3 %v", de.Keys[kAD06][0].Char, de.Keys[kAD01][2].Char, de.Level3)
	}
	fr := load(t, roots, Names{Layout: "fr"})
	if fr.Keys[kAD01][0].Char != 'a' || fr.Keys[kAE01][1].Char != '1' {
		t.Errorf("fr: AD01 %q, Shift+AE01 %q", fr.Keys[kAD01][0].Char, fr.Keys[kAE01][1].Char)
	}
	ru := load(t, roots, Names{Layout: "ru"})
	if ru.Keys[kAD01][0].Char != 'й' {
		t.Errorf("ru: AD01 %q, want й", ru.Keys[kAD01][0].Char)
	}
	if _, err := Load(roots, Names{Layout: "us", Variant: "intl"}); err != nil {
		t.Error(err)
	}
}
