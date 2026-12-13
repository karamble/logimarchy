package lighting_test

import (
	"context"
	"encoding/hex"
	"testing"

	"github.com/karamble/logimarchy/fakedev"
	"github.com/karamble/logimarchy/hidpp"
	"github.com/karamble/logimarchy/lighting"
)

func openRGB(t *testing.T, f *fakedev.Device) *hidpp.Device {
	t.Helper()
	d := hidpp.New(f.Pipe(), f.Reports, hidpp.Options{Allow: hidpp.ReadOnly.With(lighting.SetRGB).With(lighting.SetBrightness)})
	t.Cleanup(func() { d.Close(); f.Close() })
	return d
}

// A newer keyboard's clusters read like zones, its colour wave is the
// variant with a saturation, and an effect shows only after the host has
// taken the lighting over, which Apply does and ReleaseRGB undoes.
func TestRGBEffects(t *testing.T) {
	ctx := context.Background()
	f := fakedev.RGBKeyboard()
	d := openRGB(t, f)
	zones, err := lighting.ZonesRGB(ctx, d)
	if err != nil {
		t.Fatal(err)
	}
	if len(zones) != 1 || zones[0].Location != 1 || zones[0].Feature != lighting.FeatureRGB || len(zones[0].Effects) != 6 {
		t.Fatalf("zones %+v", zones)
	}
	z := zones[0]
	for _, tc := range []struct {
		e    lighting.Effect
		want string // effect index, ten parameters, flags
	}{
		{lighting.Effect{Name: "static", Color: "#00ff00"}, "01" + "00ff0002000000000000" + "01"},
		{lighting.Effect{Name: "breathe", Color: "#0000ff", PeriodMs: 3000}, "02" + "0000ff0bb80000000000" + "01"},
		// Saturation at 1, the period big-endian at 6, intensity at 8.
		{lighting.Effect{Name: "cycle", PeriodMs: 8000}, "03" + "00ff00000000" + "1f4064" + "00" + "01"},
		// And the direction last.
		{lighting.Effect{Name: "wave", PeriodMs: 5000, Direction: "left"}, "04" + "00ff00000000" + "13886406" + "01"},
	} {
		if err := lighting.Apply(ctx, d, z, lighting.Closest(z, tc.e), false); err != nil {
			t.Fatalf("%+v: %v", tc.e, err)
		}
		if got := hex.EncodeToString(f.ZoneEffect(0)); got != tc.want {
			t.Errorf("%s: %s\nwant      %s", tc.e.Name, got, tc.want)
		}
	}
	if f.SWControl != [2]byte{0x03, 0x04} {
		t.Errorf("software control %x, want the clusters and power modes", f.SWControl)
	}
	if err := lighting.Apply(ctx, d, z, lighting.Effect{Name: "static", Color: "#ffffff"}, true); err == nil {
		t.Error("an 0x8071 effect was kept in memory")
	}
	if err := lighting.ReleaseRGB(ctx, d); err != nil || f.SWControl != [2]byte{} {
		t.Errorf("release: %v, control %x", err, f.SWControl)
	}
	// Starlight is not offered, so the base colour shows.
	if got := lighting.Closest(z, lighting.Effect{Name: "starlight", Color: "#123456"}); got.Name != "static" {
		t.Errorf("starlight on this cluster is %+v", got)
	}
}

func TestBrightness(t *testing.T) {
	ctx := context.Background()
	f := fakedev.RGBKeyboard()
	d := openRGB(t, f)
	b, err := lighting.ReadBrightness(ctx, d)
	if err != nil || b != (lighting.Brightness{Min: 0, Max: 100, Current: 100}) {
		t.Fatalf("brightness %+v, %v", b, err)
	}
	if err := lighting.SetBrightnessTo(ctx, d, b, 40); err != nil || f.Brightness[2] != 40 {
		t.Errorf("set 40: %v, now %d", err, f.Brightness[2])
	}
	if err := lighting.SetBrightnessTo(ctx, d, b, 101); err == nil {
		t.Error("101 of 100 was sent")
	}
}
