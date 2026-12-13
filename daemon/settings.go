package daemon

import (
	"encoding/json"
	"errors"
	"io/fs"
)

// Settings are the panel's own settings. They live in the config
// directory, not in the shell's settings, which the plugin does not write.
type Settings struct {
	// Bar is what the bar shows beside the G: dpi, profile, or icon for
	// the G alone. Empty leaves it to the widget's barShows setting.
	Bar string `json:"bar,omitempty"`
	// PerApp turns per-app profiles on. While it is off the daemon does not
	// watch which window has the focus at all.
	PerApp bool `json:"perApp"`
}

const settingsFile = "settings.json"

func (d *Daemon) loadSettings() {
	if d.opts.Store == nil {
		return
	}
	b, err := d.opts.Store.Read(settingsFile, 0o600)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			d.log.Warn("reading the settings failed", "err", err)
		}
		return
	}
	var s Settings
	if err := json.Unmarshal(b, &s); err != nil {
		d.log.Warn("the settings do not parse", "err", err)
		return
	}
	d.mu.Lock()
	d.settings = s
	d.mu.Unlock()
}

func (d *Daemon) saveSettings(s Settings) error {
	if d.opts.Store == nil {
		return errors.New("no config directory to keep the settings in")
	}
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return d.opts.Store.Write(settingsFile, append(b, '\n'), 0o600)
}

// settingsOp answers settings.get and settings.set.
func (d *Daemon) settingsOp(op string, args json.RawMessage) (any, error) {
	if op == "settings.get" {
		d.mu.Lock()
		defer d.mu.Unlock()
		return d.settings, nil
	}
	var s Settings
	if err := json.Unmarshal(args, &s); err != nil {
		return nil, invalid("the arguments do not parse: %v", err)
	}
	switch s.Bar {
	case "", "dpi", "profile", "icon":
	default:
		return nil, invalid("the bar shows dpi, profile or icon, not %q", s.Bar)
	}
	if err := d.saveSettings(s); err != nil {
		return nil, err
	}
	d.mu.Lock()
	d.settings = s
	d.mu.Unlock()
	d.syncWatcher()
	d.broadcast("settings", s)
	return s, nil
}
