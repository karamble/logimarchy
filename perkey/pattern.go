package perkey

import (
	"fmt"
	"math"
	"time"
)

// Pattern colours a keyboard from where its keys are: a gradient across it
// in chosen colours, still, or flowing, the same colours travelling across
// it. The keyboard's firmware has no such effect, so a flow is drawn from
// the host, frame by frame.
type Pattern struct {
	// Kind is "gradient" or "flow".
	Kind string
	// Colors are the stops, two to four, spread evenly along Direction.
	Colors []Color
	// Direction is the way the colours run: right, left, up or down.
	Direction string
	// Period is how long a flow takes to pass once across the keyboard.
	Period time.Duration
}

// Pattern kinds and their limits.
const (
	PatternGradient = "gradient"
	PatternFlow     = "flow"
	MinStops        = 2
	MaxStops        = 4
)

// PatternDirections are the ways a pattern can run.
var PatternDirections = []string{"right", "left", "up", "down"}

// Check reports what is wrong with a pattern, if anything.
func (p Pattern) Check() error {
	if p.Kind != PatternGradient && p.Kind != PatternFlow {
		return fmt.Errorf("perkey: %q is neither a gradient nor a flow", p.Kind)
	}
	if len(p.Colors) < MinStops || len(p.Colors) > MaxStops {
		return fmt.Errorf("perkey: a pattern has %d to %d colours, not %d", MinStops, MaxStops, len(p.Colors))
	}
	switch p.Direction {
	case "", "right", "left", "up", "down":
	default:
		return fmt.Errorf("perkey: a pattern does not run %q", p.Direction)
	}
	if p.Kind == PatternFlow && (p.Period < time.Second || p.Period > time.Minute) {
		return fmt.Errorf("perkey: a flow passes in 1 to 60 seconds, not %v", p.Period)
	}
	return nil
}

// Positions are the keys' centres on the drawn keyboard, in key units, and
// the keyboard's width and height.
type Positions struct {
	At   map[Key][2]float64
	W, H float64
}

// PositionsOf places the keys as Layout draws them.
func PositionsOf(in Info, iso bool) Positions {
	pos := Positions{At: map[Key][2]float64{}, W: 1, H: 1}
	rows := Layout(in, iso)
	for y, row := range rows {
		x := 0.0
		for _, c := range row {
			x += c.Gap
			pos.At[c.Key] = [2]float64{x + c.W/2, float64(y) + 0.5}
			x += c.W
		}
		pos.W = math.Max(pos.W, x)
	}
	pos.H = math.Max(1, float64(len(rows)))
	return pos
}

// Paint gives every key its colour at time t: along a gradient the colours
// are spread from one side to the other; in a flow they repeat, first
// colour after the last, and move one keyboard's length every Period.
func (p Pattern) Paint(keys []Key, pos Positions, t time.Duration) map[Key]Color {
	out := make(map[Key]Color, len(keys))
	if len(p.Colors) == 0 {
		return out
	}
	shift := 0.0
	if p.Kind == PatternFlow && p.Period > 0 {
		shift = t.Seconds() / p.Period.Seconds()
	}
	for _, k := range keys {
		s := p.along(pos, k)
		if p.Kind == PatternFlow {
			out[k] = loop(p.Colors, s-shift)
		} else {
			out[k] = spread(p.Colors, s)
		}
	}
	return out
}

// along is how far a key sits in the pattern's direction, 0 to 1.
func (p Pattern) along(pos Positions, k Key) float64 {
	at := pos.At[k]
	x, y := at[0]/pos.W, at[1]/pos.H
	switch p.Direction {
	case "left":
		return 1 - x
	case "up":
		return 1 - y
	case "down":
		return y
	}
	return x
}

// spread mixes the stops linearly, the first at 0 and the last at 1.
func spread(stops []Color, s float64) Color {
	s = math.Max(0, math.Min(1, s))
	if len(stops) == 1 {
		return stops[0]
	}
	f := s * float64(len(stops)-1)
	i := int(f)
	if i >= len(stops)-1 {
		return stops[len(stops)-1]
	}
	return mix(stops[i], stops[i+1], f-float64(i))
}

// loop mixes the stops around a circle, so the last flows back into the
// first and a moving pattern has no seam.
func loop(stops []Color, s float64) Color {
	s -= math.Floor(s)
	f := s * float64(len(stops))
	i := int(f) % len(stops)
	return mix(stops[i], stops[(i+1)%len(stops)], f-math.Floor(f))
}

func mix(a, b Color, f float64) Color {
	var c Color
	for i := range c {
		c[i] = byte(math.Round(float64(a[i])*(1-f) + float64(b[i])*f))
	}
	return c
}
