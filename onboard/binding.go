package onboard

import (
	"fmt"
	"strings"
)

// Binding is one button's action, as stored in a profile: four bytes whose
// first says the kind. The encodings follow libratbag's src/hidpp20.h
// (union hidpp20_button_binding, MIT) and omalogi's src/onboard/format.rs
// (MIT OR Apache-2.0).
type Binding struct {
	// ID is the action id (see ParseAction), or "" for one this program
	// does not name.
	ID   string `json:"id"`
	Kind string `json:"kind"`
	// Text names the action for people, such as "DPI up" or "Ctrl+C".
	Text string `json:"text"`
	// Raw is the four stored bytes, which an edit leaves alone unless the
	// action itself changes.
	Raw [4]byte `json:"raw"`
	// Macro is the program a macro binding plays, read from its sector by
	// ReadMacros, or nil when it could not be read.
	Macro []MacroStep `json:"macro,omitempty"`
}

// Firmware actions, the specials with first byte 0x90.
var specials = map[byte]string{
	0x01: "wheel left",
	0x02: "wheel right",
	0x03: "DPI up",
	0x04: "DPI down",
	0x05: "DPI cycle",
	0x06: "DPI default",
	0x07: "DPI shift",
	0x08: "next profile",
	0x09: "previous profile",
	0x0A: "cycle profiles",
	0x0B: "G-Shift",
	0x0C: "battery",
	0x0D: "profile",
	0x0E: "host button",
	0x0F: "sleep",
	0x10: "mouse modes",
	0x11: "light toggle",
}

var mouseButtons = map[uint16]string{
	0x0001: "left click", 0x0002: "right click", 0x0004: "middle click",
	0x0008: "back", 0x0010: "forward", 0x0020: "button 6", 0x0040: "button 7",
	0x0080: "button 8",
}

// Keyboard modifier bits, left then right.
var modifierNames = []string{"Ctrl", "Shift", "Alt", "Super", "RCtrl", "RShift", "RAlt", "RSuper"}

// ParseBinding decodes four stored bytes.
func ParseBinding(b []byte) Binding {
	var raw [4]byte
	copy(raw[:], b)
	bind := Binding{Raw: raw, ID: ActionID(raw)}
	switch {
	case raw == [4]byte{0xFF, 0xFF, 0xFF, 0xFF}:
		bind.Kind, bind.Text = "unassigned", "unassigned"
	case raw[0] == 0x80 && raw[1] == 0x00:
		bind.Kind, bind.Text = "disabled", "disabled"
	case raw[0] == 0x80 && raw[1] == 0x01:
		mask := uint16(raw[2])<<8 | uint16(raw[3])
		bind.Kind = "mouse"
		if name, ok := mouseButtons[mask]; ok {
			bind.Text = name
		} else {
			bind.Text = fmt.Sprintf("mouse buttons %#04x", mask)
		}
	case raw[0] == 0x80 && raw[1] == 0x02:
		bind.Kind, bind.Text = "key", keyText(raw[2], raw[3])
	case raw[0] == 0x80 && raw[1] == 0x03:
		bind.Kind = "consumer"
		bind.Text = fmt.Sprintf("media %#04x", uint16(raw[2])<<8|uint16(raw[3]))
	case raw[0] == 0x90:
		bind.Kind = "special"
		if name, ok := specials[raw[1]]; ok {
			bind.Text = name
		} else {
			bind.Text = fmt.Sprintf("firmware action %#02x", raw[1])
		}
	case raw[0] == 0x00:
		bind.Kind, bind.Text = "macro", "stored macro"
	default:
		bind.Kind, bind.Text = "unknown", fmt.Sprintf("% x", raw)
	}
	return bind
}

// keyText names a key with its modifiers, from a HID keyboard usage.
func keyText(mods, usage byte) string {
	var parts []string
	for i, name := range modifierNames {
		if mods&(1<<i) != 0 {
			parts = append(parts, name)
		}
	}
	parts = append(parts, usageName(usage))
	return strings.Join(parts, "+")
}

// usageName names a HID keyboard usage, from the HID usage tables.
func usageName(u byte) string {
	switch {
	case u >= 0x04 && u <= 0x1D:
		return string(rune('A' + u - 0x04))
	case u >= 0x1E && u <= 0x26:
		return string(rune('1' + u - 0x1E))
	case u == 0x27:
		return "0"
	case u >= 0x3A && u <= 0x45:
		return fmt.Sprintf("F%d", u-0x3A+1)
	case u >= 0x68 && u <= 0x73:
		return fmt.Sprintf("F%d", u-0x68+13)
	}
	names := map[byte]string{
		0x28: "Enter", 0x29: "Esc", 0x2A: "Backspace", 0x2B: "Tab", 0x2C: "Space",
		0x2D: "-", 0x2E: "=", 0x2F: "[", 0x30: "]", 0x31: "\\", 0x33: ";", 0x34: "'",
		0x35: "`", 0x36: ",", 0x37: ".", 0x38: "/", 0x39: "CapsLock",
		0x46: "PrintScreen", 0x47: "ScrollLock", 0x48: "Pause", 0x49: "Insert",
		0x4A: "Home", 0x4B: "PageUp", 0x4C: "Delete", 0x4D: "End", 0x4E: "PageDown",
		0x4F: "Right", 0x50: "Left", 0x51: "Down", 0x52: "Up",
	}
	if n, ok := names[u]; ok {
		return n
	}
	return fmt.Sprintf("key %#02x", u)
}
