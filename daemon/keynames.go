package daemon

import (
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/karamble/logimarchy/macro"
	"github.com/karamble/logimarchy/onboard"
	"github.com/karamble/logimarchy/probe"
	"github.com/karamble/logimarchy/proto"
)

// A key a button sends is stored as a HID usage, which names a position on
// the keyboard, and onboard names positions as a US board labels them. The
// panel and the command line name keys by the character they type. These
// translate between the two through the desktop's layout, so a button set
// to ctrl+z is undo on a German keyboard too, where the key labelled Z
// sits where a US board has Y.

// storedKey names, as onboard.ParseAction reads it, the key action that
// types id's character on l. Ids that name no character key pass through.
func storedKey(id string, l *macro.Layout) (string, error) {
	mods, char, ok := charKey(id)
	if !ok || l == macro.US {
		return id, nil
	}
	s, found := l.Stroke(char)
	if !found {
		return "", &proto.Error{Kind: proto.KindInvalid, Message: fmt.Sprintf("%q is not on the %s keyboard layout", string(char), l.Name)}
	}
	pos, found := macro.US.Char(s.Code)
	if !found || !(isASCIILetter(pos) || unicode.IsDigit(pos)) {
		return "", &proto.Error{Kind: proto.KindInvalid, Message: fmt.Sprintf("a button cannot send %q: only letter and digit keys can be bound", string(char))}
	}
	if s.Shift && !slices.Contains(mods, "shift") {
		mods = append(mods, "shift")
	}
	if s.AltGr && !slices.Contains(mods, "ralt") {
		mods = append(mods, "ralt")
	}
	return "key:" + strings.Join(append(mods, string(pos)), "+"), nil
}

// shownKey is the inverse of storedKey: the character a stored key action
// types on l.
func shownKey(id string, l *macro.Layout) string {
	mods, pos, ok := charKey(id)
	if !ok || l == macro.US {
		return id
	}
	s, found := macro.US.Stroke(pos)
	if !found || s.Shift || s.AltGr {
		return id
	}
	char, found := l.Char(s.Code)
	if !found {
		return id
	}
	return "key:" + strings.Join(append(mods, string(unicode.ToLower(char))), "+")
}

// charKey splits a key action whose last key is a single character.
func charKey(id string) (mods []string, char rune, ok bool) {
	rest, isKey := strings.CutPrefix(id, "key:")
	if !isKey {
		return nil, 0, false
	}
	parts := strings.Split(rest, "+")
	last := parts[len(parts)-1]
	if utf8.RuneCountInString(last) != 1 {
		return nil, 0, false
	}
	char, _ = utf8.DecodeRuneInString(last)
	return parts[:len(parts)-1], char, true
}

func isASCIILetter(r rune) bool { return r >= 'a' && r <= 'z' }

// storedKeys translates every action of an edit.
func storedKeys(in map[int]string, l *macro.Layout) (map[int]string, error) {
	for slot, id := range in {
		s, err := storedKey(id, l)
		if err != nil {
			return nil, err
		}
		in[slot] = s
	}
	return in, nil
}

// shownBindings returns the device with every stored key action named by
// the character it types on l, and every stored macro written out as its
// steps. The snapshot is shared, so what changes is copied first.
func shownBindings(p probe.Device, l *macro.Layout) probe.Device {
	if p.Onboard == nil || l == nil {
		return p
	}
	on := *p.Onboard
	on.Profiles = make([]onboard.Profile, len(p.Onboard.Profiles))
	for i, prof := range p.Onboard.Profiles {
		prof.Buttons = shownList(prof.Buttons, l)
		prof.GShift = shownList(prof.GShift, l)
		on.Profiles[i] = prof
	}
	p.Onboard = &on
	return p
}

func shownList(in []onboard.Binding, l *macro.Layout) []onboard.Binding {
	out := make([]onboard.Binding, len(in))
	for i, b := range in {
		if b.Kind == "macro" && b.Macro != nil {
			b.Text = "macro: " + describeMacro(b.Macro, l)
		}
		if b.Kind == "key" && l != macro.US {
			if id := shownKey(b.ID, l); id != b.ID {
				b.ID = id
				_, char, _ := charKey(id)
				if j := strings.LastIndex(b.Text, "+"); j >= 0 {
					b.Text = b.Text[:j+1] + strings.ToUpper(string(char))
				} else {
					b.Text = strings.ToUpper(string(char))
				}
			}
		}
		out[i] = b
	}
	return out
}
