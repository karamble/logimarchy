package daemon

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/karamble/logimarchy/macro"
	"github.com/karamble/logimarchy/proto"
)

const (
	macrosFile = "macros.json"
	// maxMacros and maxMacroName bound what the settings hold.
	maxMacros    = 32
	maxMacroName = 64
	maxPlayDelay = 5000
)

func (d *Daemon) loadMacros() {
	if d.opts.Store == nil {
		return
	}
	b, err := d.opts.Store.Read(macrosFile, 0o600)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			d.log.Warn("reading the macros failed", "err", err)
		}
		return
	}
	var c macro.Config
	if err := json.Unmarshal(b, &c); err != nil {
		d.log.Warn("the macros do not parse", "err", err)
		return
	}
	// A macro that no longer compiles stays in the settings, where the
	// panel shows the problem, and simply does not play.
	for _, p := range d.macros.Check(c) {
		d.log.Warn("a macro has a problem", "macro", p.Name, "err", p.Error)
	}
	d.macros.Set(c)
}

func (d *Daemon) saveMacros(c macro.Config) error {
	if d.opts.Store == nil {
		return errors.New("no config directory to keep the macros in")
	}
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return d.opts.Store.Write(macrosFile, append(b, '\n'), 0o600)
}

func newMacroID() string {
	b := make([]byte, 4)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func invalid(format string, a ...any) error {
	return &proto.Error{Kind: proto.KindInvalid, Message: fmt.Sprintf(format, a...)}
}

// cleanMacros checks a new set of macros as the panel or the command line
// sent it, gives the new ones ids, and refuses anything that would not
// play.
func (d *Daemon) cleanMacros(c macro.Config) (macro.Config, error) {
	if len(c.Macros) > maxMacros {
		return c, invalid("%d macros is more than the %d this program keeps", len(c.Macros), maxMacros)
	}
	if c.Layout == "" {
		c.Layout = "auto"
	}
	if err := d.macros.CheckLayout(c.Layout); err != nil {
		return c, invalid("the layout %q cannot be used: %v; use auto for the desktop's", c.Layout, err)
	}
	ids := map[string]bool{}
	out := make([]macro.Macro, 0, len(c.Macros))
	for i, m := range c.Macros {
		m.Name = strings.TrimSpace(m.Name)
		if m.Name == "" {
			m.Name = fmt.Sprintf("Macro %d", i+1)
		}
		if utf8.RuneCountInString(m.Name) > maxMacroName || strings.ContainsFunc(m.Name, isControl) {
			return c, invalid("a macro's name is plain text of at most %d characters", maxMacroName)
		}
		m.Trigger = strings.ToLower(strings.TrimSpace(m.Trigger))
		var apps []string
		for _, a := range m.Apps {
			a = strings.TrimSpace(a)
			if a == "" {
				continue
			}
			if len(a) > maxMacroName*2 || strings.ContainsFunc(a, isControl) {
				return c, invalid("an app is a window class of at most %d characters", maxMacroName*2)
			}
			apps = append(apps, a)
		}
		m.Apps = apps
		if m.ID == "" || ids[m.ID] || len(m.ID) > 16 {
			m.ID = newMacroID()
		}
		ids[m.ID] = true
		out = append(out, m)
	}
	c.Macros = out
	if problems := d.macros.Check(c); len(problems) > 0 {
		p := problems[0]
		return c, invalid("%s: %s", p.Name, p.Error)
	}
	return c, nil
}

func isControl(r rune) bool { return r < 0x20 || r == 0x7f }

// macrosOp answers the macro ops.
func (d *Daemon) macrosOp(_ context.Context, op string, args json.RawMessage) (any, error) {
	switch op {
	case "macros.get":
		return d.macros.State(), nil
	case "macros.set":
		var c macro.Config
		if err := json.Unmarshal(args, &c); err != nil {
			return nil, invalid("the arguments do not parse: %v", err)
		}
		c, err := d.cleanMacros(c)
		if err != nil {
			return nil, err
		}
		if err := d.saveMacros(c); err != nil {
			return nil, err
		}
		d.macros.Set(c)
		st := d.macros.State()
		d.broadcast("macros", st)
		return st, nil
	case "macros.play":
		var a struct {
			Macro string `json:"macro"`
			// DelayMs lets a panel close first, so the keys reach the
			// window that had the keyboard before it.
			DelayMs int `json:"delayMs"`
		}
		if err := json.Unmarshal(args, &a); err != nil {
			return nil, invalid("the arguments do not parse: %v", err)
		}
		if a.DelayMs < 0 || a.DelayMs > maxPlayDelay {
			return nil, invalid("a delay runs from 0 to %d ms", maxPlayDelay)
		}
		if err := d.macros.PlayAfter(a.Macro, time.Duration(a.DelayMs)*time.Millisecond); err != nil {
			if errors.Is(err, macro.ErrBusy) {
				return nil, &proto.Error{Kind: "busy", Message: err.Error()}
			}
			return nil, invalid("%v", err)
		}
		return map[string]bool{"started": true}, nil
	}
	return nil, &proto.Error{Kind: proto.KindUnsupported, Message: fmt.Sprintf("unknown op %q", op)}
}
