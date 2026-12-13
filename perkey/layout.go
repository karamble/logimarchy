package perkey

// Cap is one key on the drawn keyboard: which light it is, what it says,
// how wide it is in key units, the gap before it, and for the numpad's
// plus and Enter, which reach into the row below, how many rows tall.
type Cap struct {
	Key   Key     `json:"key"`
	Label string  `json:"label"`
	W     float64 `json:"w"`
	Gap   float64 `json:"gap,omitempty"`
	H     float64 `json:"h,omitempty"`
}

func k(id byte, label string, w float64) Cap { return Cap{Key: Key{TypeKeys, id}, Label: label, W: w} }
func gap(c Cap, g float64) Cap               { c.Gap = g; return c }
func tall(c Cap) Cap                         { c.H = 2; return c }

// board is a full-size board, rows from the top, with both the ANSI keys
// and the ISO ones; Layout drops whichever the keyboard does not have, and
// the numpad on a tenkeyless one. Ids are HID keyboard usages. The G Pro's
// Fn key reports as 0xE7, where a right Super key would be. The space a
// numpad key two rows tall takes in the row below is left as a gap there.
var board = [][]Cap{
	{k(0x29, "Esc", 1), gap(k(0x3A, "F1", 1), 1), k(0x3B, "F2", 1), k(0x3C, "F3", 1), k(0x3D, "F4", 1),
		gap(k(0x3E, "F5", 1), 0.5), k(0x3F, "F6", 1), k(0x40, "F7", 1), k(0x41, "F8", 1),
		gap(k(0x42, "F9", 1), 0.5), k(0x43, "F10", 1), k(0x44, "F11", 1), k(0x45, "F12", 1),
		gap(k(0x46, "PrtSc", 1), 0.25), k(0x47, "ScrLk", 1), k(0x48, "Pause", 1)},
	{k(0x35, "`", 1), k(0x1E, "1", 1), k(0x1F, "2", 1), k(0x20, "3", 1), k(0x21, "4", 1), k(0x22, "5", 1),
		k(0x23, "6", 1), k(0x24, "7", 1), k(0x25, "8", 1), k(0x26, "9", 1), k(0x27, "0", 1), k(0x2D, "-", 1),
		k(0x2E, "=", 1), k(0x2A, "Backspace", 2),
		gap(k(0x49, "Ins", 1), 0.25), k(0x4A, "Home", 1), k(0x4B, "PgUp", 1),
		gap(k(0x53, "Num", 1), 0.25), k(0x54, "/", 1), k(0x55, "*", 1), k(0x56, "-", 1)},
	{k(0x2B, "Tab", 1.5), k(0x14, "Q", 1), k(0x1A, "W", 1), k(0x08, "E", 1), k(0x15, "R", 1), k(0x17, "T", 1),
		k(0x1C, "Y", 1), k(0x18, "U", 1), k(0x0C, "I", 1), k(0x12, "O", 1), k(0x13, "P", 1), k(0x2F, "[", 1),
		k(0x30, "]", 1), k(0x31, "\\", 1.5),
		gap(k(0x4C, "Del", 1), 0.25), k(0x4D, "End", 1), k(0x4E, "PgDn", 1),
		gap(k(0x5F, "7", 1), 0.25), k(0x60, "8", 1), k(0x61, "9", 1), tall(k(0x57, "+", 1))},
	{k(0x39, "Caps", 1.75), k(0x04, "A", 1), k(0x16, "S", 1), k(0x07, "D", 1), k(0x09, "F", 1), k(0x0A, "G", 1),
		k(0x0B, "H", 1), k(0x0D, "J", 1), k(0x0E, "K", 1), k(0x0F, "L", 1), k(0x33, ";", 1), k(0x34, "'", 1),
		k(0x32, "#", 1), k(0x28, "Enter", 2.25),
		gap(k(0x5C, "4", 1), 3.5), k(0x5D, "5", 1), k(0x5E, "6", 1)},
	{k(0xE1, "Shift", 2.25), k(0x64, "\\", 1), k(0x1D, "Z", 1), k(0x1B, "X", 1), k(0x06, "C", 1), k(0x19, "V", 1),
		k(0x05, "B", 1), k(0x11, "N", 1), k(0x10, "M", 1), k(0x36, ",", 1), k(0x37, ".", 1), k(0x38, "/", 1),
		k(0xE5, "Shift", 2.75), gap(k(0x52, "Up", 1), 1.25),
		gap(k(0x59, "1", 1), 1.25), k(0x5A, "2", 1), k(0x5B, "3", 1), tall(k(0x58, "Enter", 1))},
	{k(0xE0, "Ctrl", 1.25), k(0xE3, "Super", 1.25), k(0xE2, "Alt", 1.25), k(0x2C, "", 6.25),
		k(0xE6, "Alt", 1.25), k(0xE7, "Fn", 1.25), k(0x65, "Menu", 1.25), k(0xE4, "Ctrl", 1.25),
		gap(k(0x50, "Left", 1), 0.25), k(0x51, "Down", 1), k(0x4F, "Right", 1),
		gap(k(0x62, "0", 2), 0.25), k(0x63, ".", 1)},
}

// isoOnly and ansiOnly are the keys one physical layout has and the other
// does not.
var (
	isoOnly  = map[byte]bool{0x32: true, 0x64: true}
	ansiOnly = map[byte]bool{0x31: true}
)

// Layout returns the rows of the keys the keyboard has, drawn as an ANSI or
// an ISO board, with a numpad when the keyboard has one. Which layout the
// case has cannot be read from the keyboard: the G Pro reports the keys of
// both. On an ISO board Enter is narrower beside the extra key and left
// Shift narrower beside its own, and the room of the ANSI backslash above
// Enter stays empty; on an ANSI board the backslash takes the row's end,
// and Enter and left Shift fill the room of the ISO keys.
func Layout(in Info, iso bool) [][]Cap {
	var rows [][]Cap
	// The G logo sits on the top edge, at the left, above Esc.
	if in.Has(Key{TypeLogo, 1}) {
		rows = append(rows, []Cap{{Key: Key{TypeLogo, 1}, Label: "Logo", W: 2}})
	}
	for _, row := range board {
		var out []Cap
		var carry float64
		for _, c := range row {
			if !iso && isoOnly[c.Key.ID] {
				carry += c.Gap
				continue
			}
			if !in.Has(c.Key) || (iso && ansiOnly[c.Key.ID]) {
				carry += c.Gap + c.W
				continue
			}
			c.Gap += carry
			carry = 0
			if iso {
				switch c.Key.ID {
				case 0x28:
					c.W = 1.25
				case 0xE1:
					c.W = 1.25
				}
			}
			out = append(out, c)
		}
		if len(out) > 0 {
			rows = append(rows, out)
		}
	}
	return rows
}
