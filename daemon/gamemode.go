package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"strconv"
	"strings"

	"github.com/karamble/logimarchy/gamemode"
	"github.com/karamble/logimarchy/hidpp"
	"github.com/karamble/logimarchy/perkey"
	"github.com/karamble/logimarchy/probe"
	"github.com/karamble/logimarchy/proto"
)

// Game mode: a keyboard's game lock button disables Super, and any other
// keys it is told, while it is on. Which keys is set through the
// keyboard's DisableKeysByUsage feature, and the daemon sets them again
// whenever the keyboard arrives or the machine wakes, so the choice holds
// whatever the keyboard forgets.

const gameModeFile = "gamemode.json"

// GameMode is the keys the game lock disables, besides Super, named as the
// per-key editor names them, such as "1:2b" for Tab.
type GameMode struct {
	Keys []string `json:"keys"`
}

func (d *Daemon) loadGameMode() {
	if d.opts.Store == nil {
		return
	}
	b, err := d.opts.Store.Read(gameModeFile, 0o600)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			d.log.Warn("reading the game mode keys failed", "err", err)
		}
		return
	}
	var g GameMode
	if err := json.Unmarshal(b, &g); err != nil {
		d.log.Warn("the game mode keys do not parse", "err", err)
		return
	}
	d.mu.Lock()
	d.gameMode = g
	d.mu.Unlock()
}

// usagesOf turns key names into HID usages; only keyboard keys count.
func usagesOf(keys []string) ([]byte, error) {
	var out []byte
	for _, k := range keys {
		t, id, ok := strings.Cut(k, ":")
		if !ok || t != fmt.Sprintf("%x", perkey.TypeKeys) {
			return nil, fmt.Errorf("%q is not a keyboard key", k)
		}
		v, err := strconv.ParseUint(id, 16, 8)
		if err != nil || v == 0 {
			return nil, fmt.Errorf("%q is not a keyboard key", k)
		}
		out = append(out, byte(v))
	}
	return out, nil
}

// applyGameMode tells a keyboard the keys its game lock disables: every
// key enabled first, since disabling adds to what was there, then the
// chosen ones.
func (d *Daemon) applyGameMode(ctx context.Context, dev *hidpp.Device, p probe.Device) error {
	if !p.Has(gamemode.Feature) {
		return nil
	}
	d.mu.Lock()
	keys := d.gameMode.Keys
	d.mu.Unlock()
	usages, err := usagesOf(keys)
	if err != nil {
		return err
	}
	if err := gamemode.EnableAll(ctx, dev); err != nil {
		return err
	}
	if len(usages) == 0 {
		return nil
	}
	return gamemode.Disable(ctx, dev, usages)
}

// gameModeOp answers gamemode.get and gamemode.set.
func (d *Daemon) gameModeOp(ctx context.Context, op string, args json.RawMessage) (any, error) {
	if op == "gamemode.get" {
		d.mu.Lock()
		defer d.mu.Unlock()
		keys := d.gameMode.Keys
		if keys == nil {
			keys = []string{}
		}
		return GameMode{Keys: keys}, nil
	}
	var g GameMode
	if err := json.Unmarshal(args, &g); err != nil {
		return nil, invalid("the arguments do not parse: %v", err)
	}
	if len(g.Keys) > 64 {
		return nil, invalid("%d keys is more than game mode takes", len(g.Keys))
	}
	if _, err := usagesOf(g.Keys); err != nil {
		return nil, invalid("%v", err)
	}
	if d.opts.Store == nil {
		return nil, errors.New("no config directory to keep the game mode keys in")
	}
	b, _ := json.MarshalIndent(g, "", "  ")
	if err := d.opts.Store.Write(gameModeFile, append(b, '\n'), 0o600); err != nil {
		return nil, err
	}
	d.mu.Lock()
	d.gameMode = g
	var boards []*actor
	for _, a := range d.actors {
		boards = append(boards, a)
	}
	d.mu.Unlock()
	var errs []error
	for _, a := range boards {
		snap := a.snapshot()
		if !snap.Has(gamemode.Feature) {
			continue
		}
		err := a.do(ctx, func(c context.Context, dev *hidpp.Device) error { return d.applyGameMode(c, dev, snap) })
		if err != nil {
			errs = append(errs, err)
		}
	}
	if err := errors.Join(errs...); err != nil {
		return nil, &proto.Error{Kind: "device_error", Message: err.Error()}
	}
	return g, nil
}
