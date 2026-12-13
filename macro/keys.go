package macro

import "github.com/karamble/logimarchy/xkb"

// Linux key codes, from linux/input-event-codes.h. A key code names a place
// on the keyboard, not a character: the desktop turns it into one through
// the keyboard layout, which is why typing text needs a Layout.
const (
	keyEsc        = 1
	keyMinus      = 12
	keyEqual      = 13
	keyBackspace  = 14
	keyTab        = 15
	keyLeftBrace  = 26
	keyRightBrace = 27
	keyEnter      = 28
	keyLeftCtrl   = 29
	keySemicolon  = 39
	keyApostrophe = 40
	keyGrave      = 41
	keyLeftShift  = 42
	keyBackslash  = 43
	keyComma      = 51
	keyDot        = 52
	keySlash      = 53
	keyRightShift = 54
	keyLeftAlt    = 56
	keySpace      = 57
	keyCapsLock   = 58
	keyScrollLock = 70
	key102nd      = 86
	keyRightCtrl  = 97
	keyPrint      = 99
	keyRightAlt   = 100
	keyHome       = 102
	keyUp         = 103
	keyPageUp     = 104
	keyLeft       = 105
	keyRight      = 106
	keyEnd        = 107
	keyDown       = 108
	keyPageDown   = 109
	keyInsert     = 110
	keyDelete     = 111
	keyMute       = 113
	keyVolumeDown = 114
	keyVolumeUp   = 115
	keyPause      = 119
	keyLeftMeta   = 125
	keyRightMeta  = 126
	keyMenu       = 127
	keyNextSong   = 163
	keyPlayPause  = 164
	keyPrevSong   = 165
	keyStopCD     = 166
	keyF13        = 183
	keyF24        = 194
)

// letters holds KEY_A to KEY_Z, which do not run in alphabetical order.
var letters = [26]uint16{
	30, 48, 46, 32, 18, 33, 34, 35, 23, 36, 37, 38, 50, // a to m
	49, 24, 25, 16, 19, 31, 20, 22, 47, 17, 45, 21, 44, // n to z
}

// digits holds KEY_0 to KEY_9.
var digits = [10]uint16{11, 2, 3, 4, 5, 6, 7, 8, 9, 10}

// modifiers are the keys a combination holds while it taps its last key.
var modifiers = map[string]uint16{
	"ctrl": keyLeftCtrl, "shift": keyLeftShift, "alt": keyLeftAlt, "super": keyLeftMeta,
	"rctrl": keyRightCtrl, "rshift": keyRightShift, "altgr": keyRightAlt, "rsuper": keyRightMeta,
}

// named are the keys that type no character, so the layout does not move
// them.
var named = map[string]uint16{
	"esc": keyEsc, "backspace": keyBackspace, "tab": keyTab, "enter": keyEnter,
	"space": keySpace, "capslock": keyCapsLock, "printscreen": keyPrint,
	"scrolllock": keyScrollLock, "pause": keyPause, "insert": keyInsert,
	"delete": keyDelete, "home": keyHome, "end": keyEnd, "pageup": keyPageUp,
	"pagedown": keyPageDown, "up": keyUp, "down": keyDown, "left": keyLeft,
	"right": keyRight, "menu": keyMenu, "mute": keyMute,
	"volume-up": keyVolumeUp, "volume-down": keyVolumeDown,
	"play-pause": keyPlayPause, "next-track": keyNextSong,
	"previous-track": keyPrevSong, "stop": keyStopCD,
}

// aliases name characters that the step syntax itself uses.
var aliases = map[string]rune{"plus": '+', "comma": ','}

func init() {
	for i := range 12 {
		named[fkey(i+1)] = uint16(59 + i) // F1 to F10 are 59 to 68
	}
	named["f11"], named["f12"] = 87, 88
	for i := range 12 {
		named[fkey(13+i)] = uint16(keyF13 + i)
	}
}

func fkey(n int) string {
	if n < 10 {
		return "f" + string(rune('0'+n))
	}
	return "f" + string(rune('0'+n/10)) + string(rune('0'+n%10))
}

// TriggerCode returns the key code of a trigger, f13 to f24.
func TriggerCode(name string) (uint16, bool) {
	code, ok := named[name]
	if !ok || code < keyF13 || code > keyF24 {
		return 0, false
	}
	return code, true
}

// Stroke is how one character is typed: a key, the modifiers held for it,
// and whether it is a dead key, which types its character only when space
// follows.
type Stroke struct {
	Code  uint16
	Shift bool
	AltGr bool
	Dead  bool
}

// Layout maps characters to strokes for one keyboard layout.
type Layout struct {
	// Name is the XKB layout, such as "de".
	Name string
	// AltGr is whether the right Alt key is AltGr, which picks a third
	// character on many keys.
	AltGr bool
	chars map[rune]Stroke
	plain map[uint16]rune
}

// Stroke returns how r is typed, if it can be.
func (l *Layout) Stroke(r rune) (Stroke, bool) {
	s, ok := l.chars[r]
	return s, ok
}

// Char returns the character a key types with no modifier held, if it
// types one.
func (l *Layout) Char(code uint16) (rune, bool) {
	r, ok := l.plain[code]
	return r, ok
}

// fill sets plain, shifted and AltGr characters for one key. A zero rune
// leaves that level out.
func (l *Layout) fill(code uint16, plain, shifted, altgr rune) {
	if plain != 0 {
		l.chars[plain] = Stroke{Code: code}
		l.plain[code] = plain
	}
	if shifted != 0 {
		l.chars[shifted] = Stroke{Code: code, Shift: true}
	}
	if altgr != 0 {
		l.chars[altgr] = Stroke{Code: code, AltGr: true}
	}
}

func newLayout(name string) *Layout {
	l := &Layout{Name: name, chars: map[rune]Stroke{}, plain: map[uint16]rune{}}
	l.fill(keySpace, ' ', 0, 0)
	l.fill(keyEnter, '\n', 0, 0)
	l.fill(keyTab, '\t', 0, 0)
	return l
}

// US is the XKB layout us, no variant, built in for a system without XKB
// data to read layouts from.
var US = func() *Layout {
	l := newLayout("us")
	for i, code := range letters {
		l.fill(code, rune('a'+i), rune('A'+i), 0)
	}
	shifted := []rune(")!@#$%^&*(")
	for i, code := range digits {
		l.fill(code, rune('0'+i), shifted[i], 0)
	}
	for _, k := range []struct {
		code           uint16
		plain, shifted rune
	}{
		{keyMinus, '-', '_'}, {keyEqual, '=', '+'}, {keyLeftBrace, '[', '{'},
		{keyRightBrace, ']', '}'}, {keyBackslash, '\\', '|'}, {keySemicolon, ';', ':'},
		{keyApostrophe, '\'', '"'}, {keyGrave, '`', '~'}, {keyComma, ',', '<'},
		{keyDot, '.', '>'}, {keySlash, '/', '?'},
	} {
		l.fill(k.code, k.plain, k.shifted, 0)
	}
	return l
}()

// FromKeymap builds the table for a layout read from the system's XKB
// data. Where a character can be typed more than one way, the plainest
// wins: fewer modifiers first, and a dead key only when nothing else types
// it, since a dead key needs a space after it.
func FromKeymap(km *xkb.Keymap) *Layout {
	l := newLayout(km.Name)
	l.AltGr = km.Level3
	cost := map[rune]int{}
	for _, code := range km.Codes() {
		for level, sym := range km.Keys[code] {
			if sym.Char == 0 || (level >= 2 && !km.Level3) {
				continue
			}
			if level == 0 {
				l.plain[code] = sym.Char
			}
			r, c := sym.Char, level
			if sym.Dead {
				r, c = sym.Spaced, level+10
			}
			if r == 0 {
				continue
			}
			if old, ok := cost[r]; ok && old <= c {
				continue
			}
			cost[r] = c
			l.chars[r] = Stroke{Code: code, Shift: level%2 == 1, AltGr: level >= 2, Dead: sym.Dead}
		}
	}
	return l
}

// usageCodes maps the HID keyboard usages of the keys that type a
// character to their Linux key codes, as the kernel's HID driver does.
// The non-US # key, 0x32, sits where ANSI boards have backslash and
// shares its code.
var usageCodes = map[byte]uint16{
	0x2D: keyMinus, 0x2E: keyEqual, 0x2F: keyLeftBrace, 0x30: keyRightBrace,
	0x31: keyBackslash, 0x32: keyBackslash, 0x33: keySemicolon, 0x34: keyApostrophe,
	0x35: keyGrave, 0x36: keyComma, 0x37: keyDot, 0x38: keySlash, 0x64: key102nd,
}

// UsageCode returns the Linux key code of a character key named by its HID
// keyboard usage: a letter, a digit or a punctuation key.
func UsageCode(usage byte) (uint16, bool) {
	switch {
	case usage >= 0x04 && usage <= 0x1D:
		return letters[usage-0x04], true
	case usage >= 0x1E && usage <= 0x26:
		return digits[usage-0x1E+1], true
	case usage == 0x27:
		return digits[0], true
	}
	c, ok := usageCodes[usage]
	return c, ok
}
