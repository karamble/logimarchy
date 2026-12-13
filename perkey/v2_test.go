package perkey_test

import (
	"context"
	"testing"

	"github.com/karamble/logimarchy/fakedev"
	"github.com/karamble/logimarchy/hidpp"
	"github.com/karamble/logimarchy/perkey"
)

// A newer keyboard's zones read as the keys they light, the zones of no key
// left out, and colours go out one colour to up to thirteen keys, then the
// frame ends.
func TestPerKeyV2(t *testing.T) {
	ctx := context.Background()
	f := fakedev.RGBKeyboard()
	d := hidpp.New(f.Pipe(), f.Reports, hidpp.Options{Allow: hidpp.ReadOnly.With(perkey.SetV2)})
	t.Cleanup(func() { d.Close(); f.Close() })

	in, err := perkey.ReadInfoV2(ctx, d)
	if err != nil {
		t.Fatal(err)
	}
	// Zones 1 to 79 are A to Up, 97 and 98 the ISO key and Menu, 104 to
	// 111 the modifiers; 99 to 103 and 254 light no key drawn here.
	if !in.V2 || len(in.Keys) != 79+2+8 {
		t.Fatalf("%d keys: %+v", len(in.Keys), in)
	}
	a, up, ctrl := perkey.Key{Type: perkey.TypeKeys, ID: 0x04}, perkey.Key{Type: perkey.TypeKeys, ID: 0x52}, perkey.Key{Type: perkey.TypeKeys, ID: 0xE0}
	if !in.Has(a) || !in.Has(up) || !in.Has(ctrl) || in.Has(perkey.Key{Type: perkey.TypeKeys, ID: 0x53}) {
		t.Errorf("keys %v", in.Keys)
	}

	colors := map[perkey.Key]perkey.Color{}
	for _, k := range in.Keys {
		colors[k] = perkey.Color{0x10, 0x20, 0x30}
	}
	colors[a] = perkey.Color{0xff, 0, 0}
	colors[ctrl] = perkey.Color{0, 0xff, 0}
	if err := perkey.Apply(ctx, d, in, colors); err != nil {
		t.Fatal(err)
	}
	if f.FramesV2 != 1 || f.ZoneColors[1] != [3]byte{0xff, 0, 0} || f.ZoneColors[104] != [3]byte{0, 0xff, 0} || f.ZoneColors[79] != [3]byte{0x10, 0x20, 0x30} {
		t.Errorf("frames %d, A %x, ctrl %x, up %x", f.FramesV2, f.ZoneColors[1], f.ZoneColors[104], f.ZoneColors[79])
	}
	if len(f.ZoneColors) != len(in.Keys) {
		t.Errorf("%d zones set for %d keys", len(f.ZoneColors), len(in.Keys))
	}
}

// A keyboard busy for a moment gets the same report again a little later.
func TestPerKeyV2RetriesWhenBusy(t *testing.T) {
	ctx := context.Background()
	f := fakedev.RGBKeyboard()
	d := hidpp.New(f.Pipe(), f.Reports, hidpp.Options{Allow: hidpp.ReadOnly.With(perkey.SetV2)})
	t.Cleanup(func() { d.Close(); f.Close() })
	in, err := perkey.ReadInfoV2(ctx, d)
	if err != nil {
		t.Fatal(err)
	}
	f.BusyEvery = 3
	colors := map[perkey.Key]perkey.Color{}
	for i, k := range in.Keys {
		colors[k] = perkey.Color{byte(i), 0, 0}
	}
	if err := perkey.Apply(ctx, d, in, colors); err != nil {
		t.Fatal(err)
	}
	if f.FramesV2 != 1 || len(f.ZoneColors) != len(in.Keys) {
		t.Errorf("frames %d, %d zones set", f.FramesV2, len(f.ZoneColors))
	}
}
