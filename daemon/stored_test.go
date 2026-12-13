package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"testing"

	"github.com/karamble/logimarchy/onboard"
)

func storeOp(d *Daemon, a map[string]any) (StoreResult, error) {
	a["device"] = mouseState(d).Key
	raw, _ := json.Marshal(a)
	res, err := d.Dispatch(context.Background(), "mouse.macro.store", raw)
	if err != nil {
		return StoreResult{}, err
	}
	return res.(StoreResult), nil
}

func buttonText(d *Daemon, profile, slot int) string {
	for _, prof := range mouseState(d).Onboard.Profiles {
		if int(prof.Sector) == profile {
			return prof.Buttons[slot].Text
		}
	}
	return ""
}

// A macro stored in the mouse is compiled for the desktop's layout, takes
// a spare sector, binds the button, reads back as its steps, and comes
// out again with undo.
func TestStoreAMacroInTheMouse(t *testing.T) {
	d, mouse, _, _ := lightBenchIn(t, "de")
	op(t, d, "macros.set", map[string]any{"macros": []map[string]any{
		{"name": "salut", "steps": `"salut", ctrl+z`},
		{"name": "pause", "steps": `"a", 250ms, "b"`},
		{"name": "musique", "steps": `play-pause`},
		{"name": "long", "steps": `"` + string(bytes.Repeat([]byte("ab"), 30)) + `"`},
	}})
	before := map[uint16][]byte{}
	for s, b := range mouse.Sectors {
		before[s] = append([]byte(nil), b...)
	}

	res, err := storeOp(d, map[string]any{"macro": "salut", "profile": 1, "button": 9})
	if err != nil {
		t.Fatal(err)
	}
	if res.Sector != "0006" || res.Backup == "" || len(res.Written) != 2 || res.Bytes != 6*5+12+1 {
		t.Errorf("result %+v", res)
	}
	// On a German keyboard z is the key a US board has y on.
	want := []byte{0x43, 0x00, 0x16, 0x44, 0x00, 0x16}
	if s := mouse.Sectors[6]; !onboard.Valid(s) || !bytes.HasPrefix(s, want) ||
		!bytes.Contains(s, []byte{0x43, 0x01, 0x00, 0x43, 0x00, 0x1c, 0x44, 0x00, 0x1c, 0x44, 0x01, 0x00, 0xff}) {
		t.Errorf("sector 6 % x", s[:48])
	}
	p1, _ := onboard.ParseProfile(mouse.Sectors[1], 11)
	if p1.Buttons[8].Raw != [4]byte{0x00, 0x06, 0x00, 0x00} {
		t.Errorf("button 9 % x", p1.Buttons[8].Raw)
	}
	if got := onboard.Changed(before[1], mouse.Sectors[1]); len(got) > 6 {
		t.Errorf("profile 1 changed at %v", got)
	}
	waitFor(t, "the stored macro to show", func() bool { return buttonText(d, 1, 8) == `macro: "salut", ctrl+z` })

	// Again on the same button: the same sector, rewritten.
	if res, err := storeOp(d, map[string]any{"macro": "pause", "profile": 1, "button": 9}); err != nil || res.Sector != "0006" {
		t.Errorf("storing again: %+v, %v", res, err)
	}
	waitFor(t, "the new macro to show", func() bool { return buttonText(d, 1, 8) == `macro: "a", 250ms, "b"` })
	// Another button takes the next spare sector.
	if res, err := storeOp(d, map[string]any{"macro": "salut", "profile": 1, "button": 8}); err != nil || res.Sector != "0007" {
		t.Errorf("another button: %+v, %v", res, err)
	}

	for name, a := range map[string]map[string]any{
		"a media key":         {"macro": "musique", "profile": 1, "button": 7},
		"too long":            {"macro": "long", "profile": 1, "button": 7},
		"no such macro":       {"macro": "nothing", "profile": 1, "button": 7},
		"no such button":      {"macro": "salut", "profile": 1, "button": 12},
		"the only left click": {"macro": "salut", "profile": 1, "button": 1},
	} {
		if _, err := storeOp(d, a); err == nil {
			t.Errorf("%s was stored", name)
		}
	}

	// Undo takes back the last one; the oldest backup puts the memory back
	// as it was before the first.
	key := mouseState(d).Key
	if _, err := restoreOp(t, d, "mouse.undo", map[string]any{"device": key}); err != nil {
		t.Fatal(err)
	}
	if p1, _ := onboard.ParseProfile(mouse.Sectors[1], 11); p1.Buttons[7].Kind == "macro" || p1.Buttons[8].Kind != "macro" {
		t.Errorf("after undo, buttons 8 and 9 are %s and %s", p1.Buttons[7].Kind, p1.Buttons[8].Kind)
	}
	list := op(t, d, "mouse.backups", map[string]any{"device": key}).([]BackupView)
	first := list[len(list)-1]
	if first.Reason != "before-macro" {
		t.Fatalf("the oldest backup is %+v", first)
	}
	if _, err := restoreOp(t, d, "mouse.restore", map[string]any{"device": key, "backup": first.Name}); err != nil {
		t.Fatal(err)
	}
	for s, b := range before {
		if !bytes.Equal(mouse.Sectors[s], b) {
			t.Errorf("sector %04x is not back", s)
		}
	}
}
