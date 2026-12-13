package probe

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/karamble/logimarchy/fakedev"
	"github.com/karamble/logimarchy/hidpp"
	"github.com/karamble/logimarchy/hidraw"
)

func TestDecodeDPIList(t *testing.T) {
	for _, tc := range []struct {
		name   string
		in     []byte
		vals   []int
		ranges []DPIRange
	}{
		// 100 to 25600 in steps of 50: start, 0xE000|step, end.
		{"range", []byte{0x00, 0x64, 0xE0, 0x32, 0x64, 0x00, 0, 0}, nil, []DPIRange{{100, 25600, 50}}},
		{"list", []byte{0x01, 0x90, 0x03, 0x20, 0x06, 0x40, 0, 0}, []int{400, 800, 1600}, nil},
		{"list then range", []byte{0x00, 0xC8, 0x01, 0x90, 0xE0, 0x64, 0x0C, 0x80, 0, 0},
			[]int{200}, []DPIRange{{400, 3200, 100}}},
		// A step marker with nothing before it is a value, not a range.
		{"stray marker", []byte{0xE0, 0x32, 0, 0}, []int{0xE032}, nil},
		{"truncated", []byte{0x00}, nil, nil},
	} {
		vals, ranges := DecodeDPIList(tc.in)
		if !reflect.DeepEqual(vals, tc.vals) || !reflect.DeepEqual(ranges, tc.ranges) {
			t.Errorf("%s: got %v %v, want %v %v", tc.name, vals, ranges, tc.vals, tc.ranges)
		}
	}
}

// What the probe should say about a G502 that G HUB left in host mode: the
// state that would explain buttons doing nothing.
func TestProbeOfAHeroLeftInHostMode(t *testing.T) {
	f := fakedev.G502Hero()
	dev := hidpp.New(f.Pipe(), f.Reports, hidpp.Options{Allow: hidpp.ReadOnly, Timeout: 500 * time.Millisecond})
	defer func() { dev.Close(); f.Close() }()
	node := hidraw.Node{Name: "hidraw6", USBID: "046d:c08b", Vendor: 0x046d, Product: 0xc08b, Reports: f.Reports}

	p := Run(context.Background(), dev, node, true)
	if len(p.Errors) > 0 {
		t.Fatalf("errors: %v", p.Errors)
	}
	if p.Protocol != "4.2" || p.Kind != "mouse" || len(p.Features) != 19 {
		t.Errorf("identity: %s %s %d features", p.Protocol, p.Kind, len(p.Features))
	}
	if p.Info == nil || p.Info.UnitID != "" {
		t.Errorf("redact left the unit id in: %+v", p.Info)
	}
	if p.Onboard == nil || p.Onboard.Mode != "host" || p.Onboard.Directory != "never written" || p.Onboard.Layout != "(1,2)" {
		t.Errorf("onboard: %+v", p.Onboard)
	}
	if p.DPI == nil || p.DPI.Current != 1600 || len(p.DPI.Ranges) != 1 || p.DPI.Ranges[0] != (DPIRange{100, 25600, 50}) {
		t.Errorf("dpi: %+v", p.DPI)
	}
	if p.ReportRate == nil || !reflect.DeepEqual(p.ReportRate.SupportedMs, []int{1, 2, 4, 8}) {
		t.Errorf("rate: %+v", p.ReportRate)
	}
	for _, c := range f.Requests() {
		if !hidpp.ReadOnly.Permits(c.Feature, c.Function) {
			t.Errorf("the probe sent feature %04x function %d", c.Feature, c.Function)
		}
	}
}
