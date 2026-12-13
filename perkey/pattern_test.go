package perkey

import (
	"testing"
	"time"
)

var (
	red  = Color{255, 0, 0}
	blue = Color{0, 0, 255}
)

func row(ids ...byte) (Info, []Key) {
	var in Info
	var keys []Key
	for _, id := range ids {
		k := Key{TypeKeys, id}
		in.Keys = append(in.Keys, k)
		keys = append(keys, k)
	}
	return in, keys
}

// A gradient runs from the first colour at one side to the last at the
// other, and the other way round when it runs left.
func TestGradient(t *testing.T) {
	in, keys := row(0x29, 0x3A, 0x45, 0x48) // Esc, F1, F12, Pause on the top row
	pos := PositionsOf(in, false)
	p := Pattern{Kind: PatternGradient, Colors: []Color{red, blue}}
	got := p.Paint(keys, pos, 0)
	esc, pause := got[Key{TypeKeys, 0x29}], got[Key{TypeKeys, 0x48}]
	if esc[0] < 200 || esc[2] > 50 || pause[2] < 200 || pause[0] > 50 {
		t.Errorf("right: Esc %v, Pause %v; want red to blue", esc, pause)
	}
	p.Direction = "left"
	got = p.Paint(keys, pos, 0)
	if got[Key{TypeKeys, 0x29}][2] < 200 {
		t.Errorf("left: Esc %v, want blue", got[Key{TypeKeys, 0x29}])
	}
	if still := p.Paint(keys, pos, 10*time.Second); still[Key{TypeKeys, 0x29}] != got[Key{TypeKeys, 0x29}] {
		t.Error("a gradient moved")
	}
}

// A flow moves: half a period later a key shows what the key half a
// keyboard behind it showed, and a whole period later its own colour again.
func TestFlowMoves(t *testing.T) {
	in, keys := row(0x29, 0x3E, 0x48)
	pos := PositionsOf(in, false)
	p := Pattern{Kind: PatternFlow, Colors: []Color{red, blue}, Period: 4 * time.Second}
	start := p.Paint(keys, pos, 0)
	later := p.Paint(keys, pos, time.Second)
	again := p.Paint(keys, pos, 4*time.Second)
	k := Key{TypeKeys, 0x3E}
	if start[k] == later[k] {
		t.Errorf("a flow stood still: %v", start[k])
	}
	if d := diff(start[k], again[k]); d > 2 {
		t.Errorf("a flow did not come round after one period: %v then %v", start[k], again[k])
	}
}

func diff(a, b Color) int {
	d := 0
	for i := range a {
		x := int(a[i]) - int(b[i])
		if x < 0 {
			x = -x
		}
		d += x
	}
	return d
}

func TestPatternCheck(t *testing.T) {
	good := Pattern{Kind: PatternFlow, Colors: []Color{red, blue}, Period: 4 * time.Second}
	if err := good.Check(); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []Pattern{
		{Kind: "sparkle", Colors: []Color{red, blue}},
		{Kind: PatternGradient, Colors: []Color{red}},
		{Kind: PatternGradient, Colors: []Color{red, blue, red, blue, red}},
		{Kind: PatternGradient, Colors: []Color{red, blue}, Direction: "center-out"},
		{Kind: PatternFlow, Colors: []Color{red, blue}, Period: 100 * time.Millisecond},
	} {
		if err := bad.Check(); err == nil {
			t.Errorf("Check(%+v) passed", bad)
		}
	}
}
