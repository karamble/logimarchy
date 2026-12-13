package onboard

import (
	"fmt"
	"strconv"
	"strings"
)

// An action is what a button does, named by a short id the panel and the
// command line send:
//
//	mouse:left, mouse:back ...       a mouse button
//	key:ctrl+c, key:f13, key:space   a key with modifiers
//	media:play-pause ...             a media key
//	special:dpi-up ...               a firmware action
//	none                             nothing
//
// The ids follow omalogi's action catalog (src/onboard/action.rs, MIT OR
// Apache-2.0, copyright 2026 elberacasa) where it has one.

// ActionInfo is one entry of the catalog the panel offers.
type ActionInfo struct {
	ID    string `json:"id"`
	Text  string `json:"text"`
	Group string `json:"group"`
}

var mouseIDs = []struct {
	id   string
	mask uint16
}{
	{"left", 0x0001}, {"right", 0x0002}, {"middle", 0x0004}, {"back", 0x0008},
	{"forward", 0x0010}, {"button6", 0x0020}, {"button7", 0x0040}, {"button8", 0x0080},
}

var mediaIDs = []struct {
	id    string
	usage uint16
	text  string
}{
	{"play-pause", 0x00CD, "play or pause"},
	{"next-track", 0x00B5, "next track"},
	{"previous-track", 0x00B6, "previous track"},
	{"stop", 0x00B7, "stop"},
	{"mute", 0x00E2, "mute"},
	{"volume-up", 0x00E9, "volume up"},
	{"volume-down", 0x00EA, "volume down"},
}

var specialIDs = []struct {
	id   string
	code byte
}{
	{"wheel-left", 0x01}, {"wheel-right", 0x02}, {"dpi-up", 0x03}, {"dpi-down", 0x04},
	{"dpi-cycle", 0x05}, {"dpi-default", 0x06}, {"dpi-shift", 0x07},
	{"profile-next", 0x08}, {"profile-previous", 0x09}, {"profile-cycle", 0x0A},
	{"gshift", 0x0B},
}

var modifierIDs = []string{"ctrl", "shift", "alt", "super", "rctrl", "rshift", "ralt", "rsuper"}

// Catalog lists the actions offered for a button: the mouse buttons, the
// firmware actions, the media keys, a handful of shortcuts, and F13 to F24,
// which no keyboard has and which host macros will listen for.
func Catalog() []ActionInfo {
	var out []ActionInfo
	for _, m := range mouseIDs {
		out = append(out, ActionInfo{ID: "mouse:" + m.id, Text: mouseButtons[m.mask], Group: "mouse"})
	}
	for _, s := range specialIDs {
		out = append(out, ActionInfo{ID: "special:" + s.id, Text: specials[s.code], Group: "firmware"})
	}
	for _, m := range mediaIDs {
		out = append(out, ActionInfo{ID: "media:" + m.id, Text: m.text, Group: "media"})
	}
	for _, k := range []string{"ctrl+c", "ctrl+v", "ctrl+x", "ctrl+z", "ctrl+shift+z", "ctrl+t", "ctrl+w", "ctrl+shift+t", "super", "esc", "enter", "space", "tab", "pageup", "pagedown"} {
		a, _ := ParseAction("key:" + k)
		out = append(out, ActionInfo{ID: "key:" + k, Text: ParseBinding(a[:]).Text, Group: "keys"})
	}
	for n := 13; n <= 24; n++ {
		out = append(out, ActionInfo{ID: fmt.Sprintf("key:f%d", n), Text: fmt.Sprintf("F%d", n), Group: "for macros"})
	}
	out = append(out, ActionInfo{ID: "none", Text: "nothing", Group: "none"})
	return out
}

// namedUsages are keys other than letters, digits and function keys.
var namedUsages = map[string]byte{
	"enter": 0x28, "esc": 0x29, "backspace": 0x2A, "tab": 0x2B, "space": 0x2C,
	"minus": 0x2D, "equal": 0x2E, "capslock": 0x39, "printscreen": 0x46,
	"scrolllock": 0x47, "pause": 0x48, "insert": 0x49, "home": 0x4A,
	"pageup": 0x4B, "delete": 0x4C, "end": 0x4D, "pagedown": 0x4E,
	"right": 0x4F, "left": 0x50, "down": 0x51, "up": 0x52,
}

// keyUsage maps a key name to its HID keyboard usage.
func keyUsage(name string) (byte, bool) {
	switch {
	case len(name) == 1 && name[0] >= 'a' && name[0] <= 'z':
		return 0x04 + name[0] - 'a', true
	case len(name) == 1 && name[0] >= '1' && name[0] <= '9':
		return 0x1E + name[0] - '1', true
	case name == "0":
		return 0x27, true
	case len(name) > 1 && name[0] == 'f':
		n, err := strconv.Atoi(name[1:])
		if err != nil {
			return 0, false
		}
		switch {
		case n >= 1 && n <= 12:
			return 0x3A + byte(n-1), true
		case n >= 13 && n <= 24:
			return 0x68 + byte(n-13), true
		}
		return 0, false
	}
	u, ok := namedUsages[name]
	return u, ok
}

// ParseAction turns an action id into the four bytes a profile stores.
func ParseAction(id string) ([4]byte, error) {
	id = strings.ToLower(strings.TrimSpace(id))
	kind, arg, _ := strings.Cut(id, ":")
	switch kind {
	case "none":
		return [4]byte{0xFF, 0xFF, 0xFF, 0xFF}, nil
	case "mouse":
		for _, m := range mouseIDs {
			if m.id == arg {
				return [4]byte{0x80, 0x01, byte(m.mask >> 8), byte(m.mask)}, nil
			}
		}
	case "media":
		for _, m := range mediaIDs {
			if m.id == arg {
				return [4]byte{0x80, 0x03, byte(m.usage >> 8), byte(m.usage)}, nil
			}
		}
	case "special":
		for _, s := range specialIDs {
			if s.id == arg {
				return [4]byte{0x90, s.code, 0x00, 0x00}, nil
			}
		}
	case "key":
		parts := strings.Split(arg, "+")
		var mods byte
		var usage byte
		haveKey := false
		for i, p := range parts {
			found := false
			for bit, m := range modifierIDs {
				if p == m {
					mods |= 1 << bit
					found = true
				}
			}
			if found {
				continue
			}
			if i != len(parts)-1 {
				return [4]byte{}, fmt.Errorf("onboard: %q in %q is neither a modifier nor the last part", p, id)
			}
			u, ok := keyUsage(p)
			if !ok {
				return [4]byte{}, fmt.Errorf("onboard: %q is not a key this program knows", p)
			}
			usage, haveKey = u, true
		}
		// A modifier alone, such as super, is sent as that modifier's key.
		if !haveKey {
			if mods == 0 {
				return [4]byte{}, fmt.Errorf("onboard: %q names no key", id)
			}
			for bit := range 8 {
				if mods == 1<<bit {
					return [4]byte{0x80, 0x02, 0x00, 0xE0 + byte(bit)}, nil
				}
			}
			return [4]byte{}, fmt.Errorf("onboard: %q names only modifiers", id)
		}
		return [4]byte{0x80, 0x02, mods, usage}, nil
	}
	return [4]byte{}, fmt.Errorf("onboard: %q is not an action this program knows", id)
}

// ActionID names the action four stored bytes hold, the inverse of
// ParseAction, or "" when it is one this program does not name.
func ActionID(raw [4]byte) string {
	switch {
	case raw == [4]byte{0xFF, 0xFF, 0xFF, 0xFF}:
		return "none"
	case raw[0] == 0x80 && raw[1] == 0x01:
		mask := uint16(raw[2])<<8 | uint16(raw[3])
		for _, m := range mouseIDs {
			if m.mask == mask {
				return "mouse:" + m.id
			}
		}
	case raw[0] == 0x80 && raw[1] == 0x03:
		usage := uint16(raw[2])<<8 | uint16(raw[3])
		for _, m := range mediaIDs {
			if m.usage == usage {
				return "media:" + m.id
			}
		}
	case raw[0] == 0x90:
		for _, s := range specialIDs {
			if s.code == raw[1] {
				return "special:" + s.id
			}
		}
	case raw[0] == 0x80 && raw[1] == 0x02:
		var parts []string
		for bit, m := range modifierIDs {
			if raw[2]&(1<<bit) != 0 {
				parts = append(parts, m)
			}
		}
		if raw[3] >= 0xE0 && raw[3] <= 0xE7 && raw[2] == 0 {
			return "key:" + modifierIDs[raw[3]-0xE0]
		}
		name := usageID(raw[3])
		if name == "" {
			return ""
		}
		return "key:" + strings.Join(append(parts, name), "+")
	}
	return ""
}

func usageID(u byte) string {
	switch {
	case u >= 0x04 && u <= 0x1D:
		return string(rune('a' + u - 0x04))
	case u >= 0x1E && u <= 0x26:
		return string(rune('1' + u - 0x1E))
	case u == 0x27:
		return "0"
	case u >= 0x3A && u <= 0x45:
		return fmt.Sprintf("f%d", u-0x3A+1)
	case u >= 0x68 && u <= 0x73:
		return fmt.Sprintf("f%d", u-0x68+13)
	}
	for name, v := range namedUsages {
		if v == u {
			return name
		}
	}
	return ""
}

// sameAction reports whether two stored bindings do the same thing. A
// firmware action's last two bytes are padding: the G502 HERO stores the
// same action as 90 xx 00 00 in one profile and 90 xx ff ff in another, as
// omalogi's hardware log documents and this machine's mouse shows.
func sameAction(a, b [4]byte) bool {
	if a[0] == 0x90 && b[0] == 0x90 {
		return a[1] == b[1]
	}
	return a == b
}
