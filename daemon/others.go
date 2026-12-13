package daemon

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/karamble/logimarchy/proto"
)

// Other programs drive the same devices: Solaar, ratbagd behind Piper,
// OpenRGB, logiops, omalogi and logirgb. Two programs writing a mouse's
// memory at once can leave it in pieces, so while one of them runs the
// daemon writes nothing to a device's memory and says which is in the way.
// Effects shown for now, which the next program to set one replaces, are
// still set.

// others are the programs, by the name the kernel gives their process.
var others = map[string]string{
	"solaar":  "Solaar",
	"ratbagd": "ratbagd (Piper)",
	"openrgb": "OpenRGB",
	"logid":   "logiops",
	"omalogi": "omalogi",
	"logirgb": "logirgb",
}

// othersTTL is how long a look through /proc is trusted.
const othersTTL = 5 * time.Second

// RunningOthers lists the programs from others that are running, by
// reading the process names under proc.
func RunningOthers(proc string) []string {
	entries, err := os.ReadDir(proc)
	if err != nil {
		return nil
	}
	seen := map[string]bool{}
	for _, e := range entries {
		if !e.IsDir() || strings.Trim(e.Name(), "0123456789") != "" {
			continue
		}
		comm, err := os.ReadFile(filepath.Join(proc, e.Name(), "comm"))
		if err != nil {
			continue
		}
		if name, ok := others[strings.TrimSpace(string(comm))]; ok {
			seen[name] = true
		}
	}
	out := []string{}
	for name := range seen {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// runningOthers is RunningOthers, looked up at most every othersTTL.
func (d *Daemon) runningOthers() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.othersAt.IsZero() || time.Since(d.othersAt) > othersTTL {
		look := d.opts.Others
		if look == nil {
			look = func() []string { return RunningOthers("/proc") }
		}
		d.othersSeen, d.othersAt = look(), time.Now()
	}
	return d.othersSeen
}

// othersBlock refuses a write to a device's memory while another program
// that drives the devices runs.
func (d *Daemon) othersBlock() error {
	d.mu.Lock()
	d.othersAt = time.Time{} // a write always looks afresh
	d.mu.Unlock()
	if names := d.runningOthers(); len(names) > 0 {
		return &proto.Error{Kind: "conflict", Message: fmt.Sprintf(
			"%s is running and drives the same devices, so nothing is written to a device's memory until it is closed", strings.Join(names, " and "))}
	}
	return nil
}
