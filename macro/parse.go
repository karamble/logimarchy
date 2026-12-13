// Package macro plays host macros: short scripts of key presses, pauses and
// text that a mouse button starts.
//
// A macro is written as steps separated by commas:
//
//	ctrl+c                 a key combination, pressed and let go
//	250ms, 1.5s            a pause
//	"some text"            text, typed through the keyboard layout
//	down:shift, up:shift   a key held across the steps between
//
// Keys are named as on the keyboard: letters and digits, the characters a
// layout types, and names such as enter, esc, tab, space, f1 to f24, left,
// up, home, pageup, delete, mute, volume-up and play-pause. The modifiers
// are ctrl, shift, alt, super and altgr, with rctrl, rshift and rsuper for
// the right-hand ones. "plus" and "comma" name the two characters the
// syntax itself uses. Inside text, \" is a quote, \\ a backslash, \n enter
// and \t tab.
//
// A character key goes out as whatever key types that character on the
// desktop's layout, so ctrl+z presses the key labelled Z on a German
// keyboard too, where the US position of Z types Y.
package macro

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Limits on one macro, so a typo cannot hold keys for minutes.
const (
	MaxSource    = 4000
	MaxActions   = 8000
	MaxPause     = 30 * time.Second
	MaxTotalWait = time.Minute
)

// Action is one thing a player does: press or release a key, or wait.
type Action struct {
	Code uint16
	Down bool
	// Wait, when not zero, makes this a pause and Code meaningless.
	Wait time.Duration
}

// Parse compiles a macro's steps for a layout.
func Parse(src string, l *Layout) ([]Action, error) {
	if len(src) > MaxSource {
		return nil, fmt.Errorf("the macro is %d bytes long; the most is %d", len(src), MaxSource)
	}
	steps, err := split(src)
	if err != nil {
		return nil, err
	}
	if len(steps) == 0 {
		return nil, fmt.Errorf("the macro has no steps")
	}
	var out []Action
	var waited time.Duration
	for _, step := range steps {
		acts, err := parseStep(step, l)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", quoteStep(step), err)
		}
		for _, a := range acts {
			waited += a.Wait
		}
		out = append(out, acts...)
	}
	if waited > MaxTotalWait {
		return nil, fmt.Errorf("the macro pauses for %v in all; the most is %v", waited, MaxTotalWait)
	}
	if len(out) > MaxActions {
		return nil, fmt.Errorf("the macro presses %d keys; the most is %d", len(out)/2, MaxActions/2)
	}
	return out, nil
}

func quoteStep(s string) string {
	if len(s) > 24 {
		s = s[:21] + "..."
	}
	return strconv.Quote(s)
}

// split cuts the source at commas outside quotes and trims each step.
func split(src string) ([]string, error) {
	var steps []string
	var cur strings.Builder
	quoted, escaped := false, false
	flush := func() {
		if s := strings.TrimSpace(cur.String()); s != "" {
			steps = append(steps, s)
		}
		cur.Reset()
	}
	for _, r := range src {
		switch {
		case escaped:
			escaped = false
		case quoted && r == '\\':
			escaped = true
		case r == '"':
			quoted = !quoted
		case r == ',' && !quoted:
			flush()
			continue
		}
		cur.WriteRune(r)
	}
	if quoted {
		return nil, fmt.Errorf("a quote is not closed")
	}
	flush()
	return steps, nil
}

func parseStep(step string, l *Layout) ([]Action, error) {
	if strings.HasPrefix(step, `"`) {
		return parseText(step, l)
	}
	step = strings.ToLower(step)
	if d, ok, err := parsePause(step); ok {
		if err != nil {
			return nil, err
		}
		return []Action{{Wait: d}}, nil
	}
	if name, ok := strings.CutPrefix(step, "down:"); ok {
		code, _, err := single(name, l)
		if err != nil {
			return nil, err
		}
		return []Action{{Code: code, Down: true}}, nil
	}
	if name, ok := strings.CutPrefix(step, "up:"); ok {
		code, _, err := single(name, l)
		if err != nil {
			return nil, err
		}
		return []Action{{Code: code}}, nil
	}
	return combo(step, l)
}

// parsePause reads "250ms" or "1.5s". ok is false when the step is not a
// pause at all.
func parsePause(step string) (time.Duration, bool, error) {
	var num string
	var unit time.Duration
	switch {
	case strings.HasSuffix(step, "ms"):
		num, unit = strings.TrimSuffix(step, "ms"), time.Millisecond
	case strings.HasSuffix(step, "s"):
		num, unit = strings.TrimSuffix(step, "s"), time.Second
	default:
		return 0, false, nil
	}
	if num == "" || strings.Trim(num, "0123456789.") != "" {
		return 0, false, nil
	}
	f, err := strconv.ParseFloat(num, 64)
	if err != nil {
		return 0, true, fmt.Errorf("not a pause")
	}
	d := time.Duration(f * float64(unit))
	if d <= 0 || d > MaxPause {
		return 0, true, fmt.Errorf("a pause runs from 1ms to %v", MaxPause)
	}
	return d, true, nil
}

// single resolves one key name. extra are the modifiers the layout needs
// to type that character, such as shift for ? on a US keyboard.
func single(name string, l *Layout) (code uint16, extra []uint16, err error) {
	name = strings.TrimSpace(name)
	if c, ok := modifiers[name]; ok {
		return c, nil, nil
	}
	if c, ok := named[name]; ok {
		return c, nil, nil
	}
	r, size := utf8.DecodeRuneInString(name)
	if a, ok := aliases[name]; ok {
		r, size = a, len(name)
	}
	if name == "" || size != len(name) {
		return 0, nil, fmt.Errorf("%q is not a key this program knows", name)
	}
	s, ok := l.Stroke(r)
	if !ok {
		return 0, nil, fmt.Errorf("%q is not on the %s keyboard layout", name, l.Name)
	}
	if s.Shift {
		extra = append(extra, keyLeftShift)
	}
	if s.AltGr {
		extra = append(extra, keyRightAlt)
	}
	return s.Code, extra, nil
}

// combo taps a combination: the modifiers go down in order, the last key
// goes down and up, the modifiers come up in reverse.
func combo(step string, l *Layout) ([]Action, error) {
	parts := strings.Split(step, "+")
	var held []uint16
	for i, p := range parts {
		p = strings.TrimSpace(p)
		if i < len(parts)-1 {
			c, ok := modifiers[p]
			if !ok {
				return nil, fmt.Errorf("%q is not a modifier; only the last key of a combination can be another key", p)
			}
			held = append(held, c)
			continue
		}
		code, extra, err := single(p, l)
		if err != nil {
			return nil, err
		}
		for _, e := range extra {
			if !slices.Contains(held, e) {
				held = append(held, e)
			}
		}
		return press(held, code), nil
	}
	return nil, fmt.Errorf("an empty combination")
}

func press(held []uint16, code uint16) []Action {
	out := make([]Action, 0, 2*len(held)+2)
	for _, m := range held {
		out = append(out, Action{Code: m, Down: true})
	}
	out = append(out, Action{Code: code, Down: true}, Action{Code: code})
	for _, m := range slices.Backward(held) {
		out = append(out, Action{Code: m})
	}
	return out
}

// parseText types quoted text, one character at a time.
func parseText(step string, l *Layout) ([]Action, error) {
	if len(step) < 2 || !strings.HasSuffix(step, `"`) {
		return nil, fmt.Errorf("text runs from one quote to the next, with nothing after")
	}
	var out []Action
	escaped := false
	body := step[1 : len(step)-1]
	for _, r := range body {
		if !escaped && r == '\\' {
			escaped = true
			continue
		}
		if escaped {
			escaped = false
			switch r {
			case 'n':
				r = '\n'
			case 't':
				r = '\t'
			case '"', '\\':
			default:
				return nil, fmt.Errorf(`\%c is not an escape; use \", \\, \n or \t`, r)
			}
		} else if r == '"' {
			return nil, fmt.Errorf(`a quote inside text is written \"`)
		}
		s, ok := l.Stroke(r)
		if !ok {
			return nil, fmt.Errorf("%q cannot be typed on the %s keyboard layout", r, l.Name)
		}
		var held []uint16
		if s.Shift {
			held = append(held, keyLeftShift)
		}
		if s.AltGr {
			held = append(held, keyRightAlt)
		}
		out = append(out, press(held, s.Code)...)
		if s.Dead {
			out = append(out, press(nil, keySpace)...)
		}
	}
	if escaped {
		return nil, fmt.Errorf("the text ends in a lone backslash")
	}
	return out, nil
}
