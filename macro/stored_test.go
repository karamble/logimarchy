package macro

import (
	"slices"
	"testing"
)

// Every usage the kernel maps to a key maps back to it, but for the non-US
// # key, which shares backslash's code.
func TestHIDKeyAndKeyCodeAreInverses(t *testing.T) {
	n := 0
	for u := 0x04; u <= 0x73; u++ {
		code, ok := KeyCode(byte(u))
		if !ok {
			continue
		}
		n++
		back, mod, ok := HIDKey(code)
		want := byte(u)
		if u == 0x32 {
			want = 0x31
		}
		if !ok || back != want || mod != 0 {
			t.Errorf("usage %#02x is code %d, which is usage %#02x modifier %#02x", u, code, back, mod)
		}
	}
	if n < 90 {
		t.Errorf("only %d usages map to keys", n)
	}
	for bit := range 8 {
		code, ok := ModifierCode(1 << bit)
		if u, mod, hok := HIDKey(code); !ok || !hok || u != 0 || mod != 1<<bit {
			t.Errorf("modifier bit %d is code %d, which is %#02x %#02x", bit, code, u, mod)
		}
	}
	if _, _, ok := HIDKey(keyPlayPause); ok {
		t.Error("play-pause has a keyboard usage")
	}
}

// Format writes steps Parse reads back to the same actions, on each layout.
func TestFormatReadsBackTheSame(t *testing.T) {
	for _, tc := range []struct {
		layout *Layout
		src    string
		want   string
		// loose marks steps that read back to other actions which type the
		// same: shift held across two letters comes back as two capitals.
		loose bool
	}{
		{US, `"hello"`, `"hello"`, false},
		{US, `ctrl+c, 50ms, ctrl+v`, `ctrl+c, 50ms, ctrl+v`, false},
		{US, `"Hi!", enter`, `"Hi!\n"`, false},
		{US, `down:shift, a, b, up:shift`, `"AB"`, true},
		{US, `super, 2s, ctrl+shift`, `super, 2s, ctrl+shift`, false},
		{US, `ctrl+alt+delete`, `ctrl+alt+delete`, false},
		{US, `ctrl+plus, f13`, `ctrl+shift+=, f13`, false},
		{US, `down:ctrl`, `down:ctrl`, false},
		{mustLayout("fr", ""), `"Bonjour, été", 1.5s, ctrl+z`, `"Bonjour, été", 1500ms, ctrl+z`, false},
		{mustLayout("fr", ""), `"x^2 ?"`, `"x^2 ?"`, false},
		{mustLayout("de", ""), `ctrl+z, "y"`, `ctrl+z, "y"`, false},
	} {
		acts, err := Parse(tc.src, tc.layout)
		if err != nil {
			t.Fatalf("%s on %s: %v", tc.src, tc.layout.Name, err)
		}
		got := Format(acts, tc.layout)
		if got != tc.want {
			t.Errorf("%s on %s formats as %s, want %s", tc.src, tc.layout.Name, got, tc.want)
		}
		again, err := Parse(got, tc.layout)
		if err != nil || (!tc.loose && !slices.Equal(again, acts)) {
			t.Errorf("%s on %s does not read back: %v\n%v\n%v", got, tc.layout.Name, err, again, acts)
		}
	}
}
