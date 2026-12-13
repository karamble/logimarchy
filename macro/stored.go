package macro

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

// A macro stored in a mouse's memory names keys by HID keyboard usage, as
// the mouse sends them, where a macro played here names them by Linux key
// code. These translate between the two, as the kernel's HID driver maps
// one to the other, and write a stored macro back in the step syntax.

// modifierBits are the modifier keys by their bit in a HID keyboard report,
// left Ctrl first.
var modifierBits = [8]uint16{keyLeftCtrl, keyLeftShift, keyLeftAlt, keyLeftMeta, keyRightCtrl, keyRightShift, keyRightAlt, keyRightMeta}

// namedUsages are the keys that type no character, by HID usage.
var namedUsages = map[uint16]byte{
	keyEnter: 0x28, keyEsc: 0x29, keyBackspace: 0x2A, keyTab: 0x2B, keySpace: 0x2C,
	keyCapsLock: 0x39, keyPrint: 0x46, keyScrollLock: 0x47, keyPause: 0x48,
	keyInsert: 0x49, keyHome: 0x4A, keyPageUp: 0x4B, keyDelete: 0x4C, keyEnd: 0x4D,
	keyPageDown: 0x4E, keyRight: 0x4F, keyLeft: 0x50, keyDown: 0x51, keyUp: 0x52,
	keyMenu: 0x65,
}

// HIDKey returns the HID keyboard usage of a key, or for a modifier its bit
// with usage 0. Media keys have no keyboard usage: a mouse sends them as
// consumer controls, which a stored macro does not.
func HIDKey(code uint16) (usage, modifier byte, ok bool) {
	if i := slices.Index(modifierBits[:], code); i >= 0 {
		return 0, 1 << i, true
	}
	if i := slices.Index(letters[:], code); i >= 0 {
		return byte(0x04 + i), 0, true
	}
	if i := slices.Index(digits[:], code); i == 0 {
		return 0x27, 0, true
	} else if i > 0 {
		return byte(0x1E + i - 1), 0, true
	}
	switch {
	case code >= 59 && code <= 68: // F1 to F10
		return byte(0x3A + code - 59), 0, true
	case code == 87 || code == 88: // F11, F12
		return byte(0x44 + code - 87), 0, true
	case code >= keyF13 && code <= keyF24:
		return byte(0x68 + code - keyF13), 0, true
	}
	if u, ok := namedUsages[code]; ok {
		return u, 0, true
	}
	for u, c := range usageCodes {
		// The non-US # key shares backslash's code; backslash is the one
		// sent for it.
		if c == code && u != 0x32 {
			return u, 0, true
		}
	}
	return 0, 0, false
}

// KeyCode is the inverse of HIDKey for a usage: the Linux key code the
// kernel reports for it.
func KeyCode(usage byte) (uint16, bool) {
	if c, ok := UsageCode(usage); ok {
		return c, true
	}
	switch {
	case usage >= 0x3A && usage <= 0x43:
		return uint16(59 + usage - 0x3A), true
	case usage == 0x44 || usage == 0x45:
		return uint16(87 + usage - 0x44), true
	case usage >= 0x68 && usage <= 0x73:
		return uint16(keyF13 + usage - 0x68), true
	}
	for c, u := range namedUsages {
		if u == usage {
			return c, true
		}
	}
	return 0, false
}

// ModifierCode returns the key code of the lowest modifier bit set in bits.
func ModifierCode(bits byte) (uint16, bool) {
	for i, c := range modifierBits {
		if bits&(1<<i) != 0 {
			return c, true
		}
	}
	return 0, false
}

// Format writes actions back as steps that Parse reads to the same
// actions: a run of characters the layout types becomes quoted text, any
// other tap a combination, a pause a pause, and a key held across steps
// down: and up:.
func Format(acts []Action, l *Layout) string {
	var steps []string
	var text strings.Builder
	flush := func() {
		if text.Len() > 0 {
			steps = append(steps, `"`+text.String()+`"`)
			text.Reset()
		}
	}
	emit := func(s string) {
		flush()
		steps = append(steps, s)
	}
	var held []uint16
	used := map[uint16]bool{}
	skipSpace := false
	for i := 0; i < len(acts); i++ {
		a := acts[i]
		switch {
		case a.Wait > 0:
			emit(formatPause(a.Wait))
		case isModifier(a.Code) && a.Down:
			held = append(held, a.Code)
			used[a.Code] = false
		case isModifier(a.Code):
			j := slices.Index(held, a.Code)
			if j < 0 {
				emit("up:" + keyName(a.Code, l))
				continue
			}
			if !used[a.Code] {
				// A modifier pressed and let go with no key between is a
				// combination of the modifiers held, ending in it.
				names := make([]string, 0, len(held))
				for _, h := range held {
					if h != a.Code {
						names = append(names, keyName(h, l))
						used[h] = true
					}
				}
				emit(strings.Join(append(names, keyName(a.Code, l)), "+"))
			}
			held = slices.Delete(held, j, j+1)
		case a.Down && i+1 < len(acts) && acts[i+1].Code == a.Code && !acts[i+1].Down && acts[i+1].Wait == 0:
			i++
			for _, h := range held {
				used[h] = true
			}
			if skipSpace && a.Code == keySpace && len(held) == 0 {
				skipSpace = false
				continue
			}
			skipSpace = false
			if r, dead, ok := l.typed(a.Code, held); ok {
				text.WriteString(escapeText(r))
				skipSpace = dead
				continue
			}
			names := make([]string, 0, len(held)+1)
			for _, h := range held {
				names = append(names, keyName(h, l))
			}
			emit(strings.Join(append(names, keyName(a.Code, l)), "+"))
		case a.Down:
			emit("down:" + keyName(a.Code, l))
		default:
			emit("up:" + keyName(a.Code, l))
		}
	}
	flush()
	for _, h := range held {
		steps = append(steps, "down:"+keyName(h, l))
	}
	return strings.Join(steps, ", ")
}

func isModifier(code uint16) bool { return slices.Contains(modifierBits[:], code) }

// typed returns the character a tap of code types with exactly the
// modifiers held, if they are only shift and AltGr and the layout types
// one that way.
func (l *Layout) typed(code uint16, held []uint16) (r rune, dead bool, ok bool) {
	var shift, altgr bool
	for _, h := range held {
		switch h {
		case keyLeftShift, keyRightShift:
			shift = true
		case keyRightAlt:
			if !l.AltGr {
				return 0, false, false
			}
			altgr = true
		default:
			return 0, false, false
		}
	}
	for c, s := range l.chars {
		if s.Code == code && s.Shift == shift && s.AltGr == altgr && (!ok || c < r) {
			r, dead, ok = c, s.Dead, true
		}
	}
	return r, dead, ok
}

// keyName names a key as a step does.
func keyName(code uint16, l *Layout) string {
	for name, c := range modifiers {
		if c == code {
			return name
		}
	}
	best := ""
	for name, c := range named {
		if c == code && (best == "" || name < best) {
			best = name
		}
	}
	if best != "" {
		return best
	}
	if r, ok := l.Char(code); ok {
		for name, a := range aliases {
			if a == r {
				return name
			}
		}
		return string(r)
	}
	return fmt.Sprintf("key %d", code)
}

func escapeText(r rune) string {
	switch r {
	case '"':
		return `\"`
	case '\\':
		return `\\`
	case '\n':
		return `\n`
	case '\t':
		return `\t`
	}
	return string(r)
}

func formatPause(d time.Duration) string {
	if d%time.Second == 0 {
		return fmt.Sprintf("%ds", d/time.Second)
	}
	return fmt.Sprintf("%dms", d.Milliseconds())
}
