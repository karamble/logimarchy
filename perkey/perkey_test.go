package perkey_test

import (
	"context"
	"testing"

	"github.com/karamble/logimarchy/fakedev"
	"github.com/karamble/logimarchy/hidpp"
	"github.com/karamble/logimarchy/perkey"
)

func open(t *testing.T, f *fakedev.Device) *hidpp.Device {
	t.Helper()
	d := hidpp.New(f.Pipe(), f.Reports, hidpp.Options{Allow: hidpp.ReadOnly.With(perkey.Set)})
	t.Cleanup(func() { d.Close(); f.Close() })
	return d
}

// The key list reads across pages of fourteen, for every type.
func TestReadInfo(t *testing.T) {
	f := fakedev.GProKeyboard()
	d := open(t, f)
	in, err := perkey.ReadInfo(context.Background(), d)
	if err != nil {
		t.Fatal(err)
	}
	want := len(f.PerKey[0x0001]) + 1 + 4
	if len(in.Keys) != want {
		t.Fatalf("got %d keys, want %d", len(in.Keys), want)
	}
	for _, k := range []perkey.Key{{Type: perkey.TypeKeys, ID: 0x04}, {Type: perkey.TypeKeys, ID: 0xE7}, {Type: perkey.TypeLogo, ID: 1}} {
		if !in.Has(k) {
			t.Errorf("missing %+v", k)
		}
	}
	// The controller lists the keys of both layouts, and the page past its
	// list is empty: the 11 phantom keys in the count are not read.
	if !in.Has(perkey.Key{Type: perkey.TypeKeys, ID: 0x31}) || !in.Has(perkey.Key{Type: perkey.TypeKeys, ID: 0x64}) {
		t.Error("the controller's ANSI or ISO key is missing")
	}
}

// Colours go out fourteen to a frame, and show only after the flush.
func TestApplyPacesFramesAndFlushes(t *testing.T) {
	f := fakedev.GProKeyboard()
	d := open(t, f)
	ctx := context.Background()
	in, err := perkey.ReadInfo(ctx, d)
	if err != nil {
		t.Fatal(err)
	}
	colors := map[perkey.Key]perkey.Color{}
	for _, k := range in.Keys {
		if k.Type == perkey.TypeKeys {
			colors[k] = perkey.Color{0x10, 0x20, 0x30}
		}
	}
	colors[perkey.Key{Type: perkey.TypeKeys, ID: 0x1A}] = perkey.Color{0xFF, 0, 0}       // W in red
	colors[perkey.Key{Type: perkey.TypeKeys, ID: 0x99}] = perkey.Color{0xFF, 0xFF, 0xFF} // not on the board
	if err := perkey.Apply(ctx, d, in, colors); err != nil {
		t.Fatal(err)
	}
	if c := f.KeyColor(perkey.TypeKeys, 0x1A); c != [3]byte{0xFF, 0, 0} {
		t.Errorf("W is %v", c)
	}
	if c := f.KeyColor(perkey.TypeKeys, 0x04); c != [3]byte{0x10, 0x20, 0x30} {
		t.Errorf("A is %v", c)
	}
	if f.FlushCount() != 1 {
		t.Errorf("flushed %d times", f.FlushCount())
	}
	frames := 0
	for _, c := range f.Requests() {
		if c.Feature == perkey.Feature && c.Function == 3 {
			frames++
			if c.Size != 64 || c.Params[3] > 14 {
				t.Errorf("a frame of %d bytes with %d keys", c.Size, c.Params[3])
			}
		}
	}
	keys := len(f.PerKey[0x0001])
	if want := (keys + 13) / 14; frames != want {
		t.Errorf("%d frames for %d keys, want %d", frames, keys, want)
	}
}

// The same key list draws as either board; the choice decides which of the
// layout-specific keys appear and how wide Enter is.
func TestLayoutIsAChoice(t *testing.T) {
	f := fakedev.GProKeyboard()
	d := open(t, f)
	in, _ := perkey.ReadInfo(context.Background(), d)
	for _, iso := range []bool{false, true} {
		rows := perkey.Layout(in, iso)
		if len(rows) != 7 { // the logo and six rows of keys
			t.Fatalf("iso %v: %d rows", iso, len(rows))
		}
		if logo := rows[0]; len(logo) != 1 || logo[0].Key != (perkey.Key{Type: perkey.TypeLogo, ID: 1}) {
			t.Errorf("iso %v: the top row is %+v, not the logo", iso, logo)
		}
		has := map[byte]bool{}
		var enter float64
		for _, row := range rows {
			for _, c := range row {
				if c.Key.Type == perkey.TypeKeys {
					has[c.Key.ID] = true
					if c.Key.ID == 0x28 {
						enter = c.W
					}
				}
			}
		}
		if iso && (!has[0x64] || !has[0x32] || has[0x31] || enter != 1.25) {
			t.Errorf("ISO drawn wrong: %v %v %v enter %v", has[0x64], has[0x32], has[0x31], enter)
		}
		if !iso && (has[0x64] || has[0x32] || !has[0x31] || enter != 2.25) {
			t.Errorf("ANSI drawn wrong: %v %v %v enter %v", has[0x64], has[0x32], has[0x31], enter)
		}
	}
}

// x returns where each key starts in its row, in key units.
func x(rows [][]perkey.Cap) map[byte]float64 {
	out := map[byte]float64{}
	for _, row := range rows {
		at := 0.0
		for _, c := range row {
			at += c.Gap
			out[c.Key.ID] = at
			at += c.W
		}
	}
	return out
}

// A full-size board gets its numpad, lined up beside the navigation keys,
// with plus and Enter two rows tall; the alphanumeric block lines up on
// both layouts.
func TestFullSizeLayout(t *testing.T) {
	in := perkey.Info{Types: perkey.TypeKeys}
	for u := byte(0x04); u <= 0x65; u++ {
		in.Keys = append(in.Keys, perkey.Key{Type: perkey.TypeKeys, ID: u})
	}
	for u := byte(0xE0); u <= 0xE7; u++ {
		in.Keys = append(in.Keys, perkey.Key{Type: perkey.TypeKeys, ID: u})
	}
	for _, iso := range []bool{false, true} {
		rows := perkey.Layout(in, iso)
		at := x(rows)
		for _, id := range []byte{0x53, 0x5F, 0x5C, 0x59, 0x62} {
			if at[id] != 18.5 {
				t.Errorf("iso %v: numpad key %#02x starts at %v, not 18.5", iso, id, at[id])
			}
		}
		if at[0x57] != 21.5 || at[0x58] != 21.5 {
			t.Errorf("iso %v: plus at %v, Enter at %v", iso, at[0x57], at[0x58])
		}
		if at[0x1D] != 2.25 || at[0x04] != 1.75 || at[0x52] != 16.25 {
			t.Errorf("iso %v: Z at %v, A at %v, Up at %v", iso, at[0x1D], at[0x04], at[0x52])
		}
		for _, row := range rows {
			for _, c := range row {
				if tallKey := c.Key.ID == 0x57 || c.Key.ID == 0x58; tallKey != (c.H == 2) {
					t.Errorf("iso %v: key %#02x is %v rows tall", iso, c.Key.ID, c.H)
				}
			}
		}
	}
	if at := x(perkey.Layout(in, false)); at[0x28] != 12.75 {
		t.Errorf("ANSI Enter starts at %v, not after the quote key", at[0x28])
	}
}

// On an ANSI board Enter and left Shift fill the room of the ISO keys
// beside them, so nothing after them moves.
func TestANSIKeysLineUp(t *testing.T) {
	in := perkey.Info{Types: perkey.TypeKeys}
	for u := byte(0x04); u <= 0x65; u++ {
		in.Keys = append(in.Keys, perkey.Key{Type: perkey.TypeKeys, ID: u})
	}
	for u := byte(0xE0); u <= 0xE7; u++ {
		in.Keys = append(in.Keys, perkey.Key{Type: perkey.TypeKeys, ID: u})
	}
	for _, iso := range []bool{false, true} {
		at := map[byte]float64{}
		for _, row := range perkey.Layout(in, iso) {
			x := 0.0
			for _, c := range row {
				x += c.Gap
				at[c.Key.ID] = x
				x += c.W
			}
		}
		if at[0x1D] != 2.25 || at[0x52] != 16.25 || (!iso && at[0x28] != 12.75) {
			t.Errorf("iso %v: Z at %v, Up at %v, Enter at %v", iso, at[0x1D], at[0x52], at[0x28])
		}
	}
}
