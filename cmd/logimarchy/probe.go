package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/karamble/logimarchy/backup"
	"github.com/karamble/logimarchy/hidpp"
	"github.com/karamble/logimarchy/hidraw"
	"github.com/karamble/logimarchy/onboard"
	"github.com/karamble/logimarchy/probe"
	"github.com/karamble/logimarchy/receiver"
	"github.com/karamble/logimarchy/store"
)

// runAccess reports whether each Logitech HID++ interface can be opened,
// and for each that cannot, the rule that would let the user open it and
// the command that installs it, and the old rule of an earlier guide with
// the command that takes it out. With --commands it prints those commands
// alone, one per line, to be read and then pasted into a terminal.
func runAccess(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("access", flag.ContinueOnError)
	fs.SetOutput(stderr)
	commands := fs.Bool("commands", false, "print only the command that adds each device not added yet")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	mem := openMemory()
	if mem != nil {
		defer mem.Close()
	}
	r, err := probe.ScanAccess(mem)
	if err != nil {
		fmt.Fprintf(stderr, "logimarchy: %v\n", err)
		return 1
	}
	if !*commands {
		return printJSON(stdout, stderr, r)
	}
	// The old rule comes first: while it is there, every device is open
	// whether it was added or not.
	if r.Legacy != nil {
		fmt.Fprintln(stdout, r.Legacy.Command)
	}
	// A device rule an earlier version wrote is rewritten, and the device
	// then plugged in again, which no command does.
	for _, o := range r.Outdated {
		fmt.Fprintln(stdout, o.Command)
	}
	if len(r.Outdated) > 0 {
		fmt.Fprintln(stderr, "logimarchy: after rewriting a rule from an earlier version, unplug that device and plug it back in")
	}
	// Once it is gone, what it opened stays open until the devices are
	// plugged in again; no command does that, so it is said, not printed.
	if len(r.Lingering) > 0 {
		fmt.Fprintf(stderr, "logimarchy: the old rule is gone, but %s keep the access it gave until their devices are plugged in again or the machine restarts\n",
			strings.Join(r.Lingering, ", "))
	}
	for _, n := range r.Nodes {
		switch {
		case n.Add != nil:
			fmt.Fprintln(stdout, n.Add.Command)
		case n.AddError != "":
			fmt.Fprintf(stderr, "logimarchy: %s: %s\n", n.Name, n.AddError)
		}
	}
	return 0
}

// openMemory opens the config directory, where seeing the old rule is
// remembered, or says nil when it cannot.
func openMemory() *store.Dir {
	path, err := store.DefaultDir()
	if err != nil {
		return nil
	}
	d, err := store.Open(path)
	if err != nil {
		return nil
	}
	return d
}

// openAll opens every Logitech HID++ interface the user may open, under the
// read-only allowlist, and reports the rest.
func openAll(nodes []hidraw.Node, each func(hidraw.Node, *hidpp.Device), denied func(hidraw.Node, error)) {
	for _, n := range nodes {
		if n.Receiver {
			openSlots(n, each, denied)
			continue
		}
		dev, err := hidpp.Open(n, hidpp.Options{SoftwareID: hidpp.SoftwareIDCLI, Allow: hidpp.ReadOnly})
		if err != nil {
			denied(n, err)
			continue
		}
		each(n, dev)
		dev.Close()
	}
}

// openSlots opens each device online behind a receiver. It only reads and
// asks: a receiver whose connection reports are off is reported as such
// rather than switched.
func openSlots(n hidraw.Node, each func(hidraw.Node, *hidpp.Device), denied func(hidraw.Node, error)) {
	bus, err := hidpp.OpenBus(n)
	if err != nil {
		denied(n, err)
		return
	}
	defer bus.Close()
	ctl := bus.Device(hidpp.Options{Index: hidpp.DeviceDirect, SoftwareID: hidpp.SoftwareIDCLI, Registers: []byte{receiver.RegConnections}})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	links, err := receiver.List(ctx, ctl, bus.Links(), 300*time.Millisecond)
	cancel()
	if err != nil {
		denied(n, err)
		return
	}
	for _, l := range links {
		if !l.Online() {
			continue
		}
		dev := bus.Device(hidpp.Options{Index: l.Slot, SoftwareID: hidpp.SoftwareIDCLI, Allow: hidpp.ReadOnly})
		each(n.InSlot(l.Slot, l.WPID), dev)
		dev.Close()
	}
}

type probeReport struct {
	Devices []probe.Device `json:"devices"`
}

// runProbe asks every reachable Logitech device what it is and what it can
// do. It reads and never writes.
func runProbe(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("probe", flag.ContinueOnError)
	fs.SetOutput(stderr)
	redact := fs.Bool("redact", false, "leave out unit ids, for sharing the output")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	nodes, err := hidraw.Scan(hidraw.SysfsClass)
	if err != nil {
		fmt.Fprintf(stderr, "logimarchy: %v\n", err)
		return 1
	}
	r := probeReport{Devices: []probe.Device{}}
	openAll(nodes, func(n hidraw.Node, dev *hidpp.Device) {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		r.Devices = append(r.Devices, probe.Run(ctx, dev, n, *redact))
	}, func(n hidraw.Node, err error) {
		p := probe.Device{Node: n}
		p.Fail("open", err)
		r.Devices = append(r.Devices, p)
	})
	return printJSON(stdout, stderr, r)
}

type backupResult struct {
	Device  string            `json:"device"`
	Path    string            `json:"path,omitempty"`
	Mode    string            `json:"mode,omitempty"`
	Sectors map[string]string `json:"sectors,omitempty"`
	Blank   []string          `json:"blank,omitempty"`
	Empty   []string          `json:"empty,omitempty"`
	Invalid []string          `json:"invalid,omitempty"`
	Factory []string          `json:"factory,omitempty"`
	Refused int               `json:"refused,omitempty"`
	Error   string            `json:"error,omitempty"`
}

// runBackup snapshots the onboard memory of every reachable device that has
// one, into ~/.config/logimarchy/backups/.
func runBackup(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("backup", flag.ContinueOnError)
	fs.SetOutput(stderr)
	reason := fs.String("reason", "manual", "a word saying why, kept in the file name")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	dirPath, err := store.DefaultDir()
	if err != nil {
		fmt.Fprintf(stderr, "logimarchy: %v\n", err)
		return 1
	}
	dir, err := store.Open(dirPath)
	if err != nil {
		fmt.Fprintf(stderr, "logimarchy: %v\n", err)
		return 1
	}
	defer dir.Close()
	nodes, err := hidraw.Scan(hidraw.SysfsClass)
	if err != nil {
		fmt.Fprintf(stderr, "logimarchy: %v\n", err)
		return 1
	}
	results := []backupResult{}
	failed := false
	openAll(nodes, func(n hidraw.Node, dev *hidpp.Device) {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		if has, err := dev.Has(ctx, onboard.Feature); err != nil || !has {
			return
		}
		res := backupResult{Device: n.ID()}
		who := backup.Device{ID: n.ID(), Name: n.HIDName}
		if name, err := dev.Name(ctx); err == nil {
			who.Name = name
		}
		if info, err := dev.Info(ctx); err == nil {
			who.UnitID, who.Firmware = info.UnitID, info.Firmware
		}
		b, err := backup.Take(ctx, dev, who, *reason, time.Now())
		if err == nil {
			res.Path, err = b.Save(dir)
		}
		if err != nil {
			res.Error = err.Error()
			failed = true
		} else {
			res.Mode, res.Sectors, res.Refused = b.Mode, b.Digests(), len(b.Refused)
			res.Blank, res.Empty, res.Invalid, res.Factory = b.Blank, b.Empty, b.Invalid, b.Factory
		}
		results = append(results, res)
	}, func(n hidraw.Node, err error) {
		results = append(results, backupResult{Device: n.ID(), Error: err.Error()})
		failed = true
	})
	if code := printJSON(stdout, stderr, map[string]any{"backups": results}); code != 0 {
		return code
	}
	if failed {
		return 1
	}
	return 0
}
