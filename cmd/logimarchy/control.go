package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
)

// The verbs here do what the panel does, from a terminal: each asks the
// running daemon, which holds the devices, and prints its answer as JSON.

// printAsk sends one request and prints the result, or says why it could
// not on one line of stderr.
func printAsk(op string, args any, timeout time.Duration, stdout, stderr io.Writer) int {
	res, err := ask(op, args, timeout)
	if err != nil {
		return explain(err, stderr)
	}
	var v any
	if json.Unmarshal(res, &v) != nil {
		fmt.Fprintln(stderr, "logimarchy: the daemon's answer is not JSON")
		return 1
	}
	return printJSON(stdout, stderr, v)
}

func explain(err error, stderr io.Writer) int {
	if errors.Is(err, errNoDaemon) {
		fmt.Fprintln(stderr, "logimarchy: this needs the daemon, which runs while the plugin is enabled")
	} else {
		fmt.Fprintf(stderr, "logimarchy: %v\n", err)
	}
	return 1
}

// oneArg parses flags that may come before or after a single argument.
func oneArg(fs *flag.FlagSet, args []string, what string, stderr io.Writer) (string, bool) {
	var rest []string
	for len(args) > 0 {
		if err := fs.Parse(args); err != nil {
			return "", false
		}
		args = fs.Args()
		if len(args) > 0 {
			rest = append(rest, args[0])
			args = args[1:]
		}
	}
	if len(rest) != 1 {
		fmt.Fprintf(stderr, "usage: logimarchy %s %s\n", fs.Name(), what)
		return "", false
	}
	return rest[0], true
}

// runProfile switches the mouse to a stored profile, for now only.
func runProfile(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("profile", flag.ContinueOnError)
	fs.SetOutput(stderr)
	device := fs.String("device", "", "the device key from status; the first mouse when empty")
	arg, ok := oneArg(fs, args, "N [--device KEY]", stderr)
	if !ok {
		return 2
	}
	n, err := strconv.Atoi(arg)
	if err != nil || n < 1 {
		fmt.Fprintf(stderr, "logimarchy: %q is not a profile number\n", arg)
		return 2
	}
	return askAndPrint("mouse.profile.select", map[string]any{"profile": n}, *device, 10*time.Second, stdout, stderr)
}

// runDPI switches the mouse to one of the active profile's DPI steps,
// counted from 1 as the panel shows them.
func runDPI(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("dpi", flag.ContinueOnError)
	fs.SetOutput(stderr)
	device := fs.String("device", "", "the device key from status; the first mouse when empty")
	arg, ok := oneArg(fs, args, "STEP [--device KEY]", stderr)
	if !ok {
		return 2
	}
	n, err := strconv.Atoi(arg)
	if err != nil || n < 1 {
		fmt.Fprintf(stderr, "logimarchy: %q is not a DPI step; steps are counted from 1\n", arg)
		return 2
	}
	return askAndPrint("mouse.dpi.select", map[string]any{"index": n - 1}, *device, 10*time.Second, stdout, stderr)
}

// runLight sets the lighting: the theme's colour, a colour of its own, or
// off, on one device or as the shared choice.
func runLight(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("light", flag.ContinueOnError)
	fs.SetOutput(stderr)
	device := fs.String("device", "", "the device key from status; without it, every device without its own lighting")
	effect := fs.String("effect", "static", "static or breathe, and for a colour also cycle or wave")
	save := fs.Bool("save", false, "also keep it in the device's memory")
	accept := fs.Bool("accept", false, "with --save, write even though this layout is not verified on hardware yet")
	arg, ok := oneArg(fs, args, "theme|off|#RRGGBB [--effect E] [--device KEY] [--save] [--accept]", stderr)
	if !ok {
		return 2
	}
	req := map[string]any{"device": *device}
	switch strings.ToLower(arg) {
	case "theme":
		req["source"], req["effect"] = "theme", *effect
	case "off":
		req["source"], req["manual"] = "manual", map[string]any{"effect": "off"}
	default:
		req["source"], req["manual"] = "manual", map[string]any{"effect": *effect, "color": arg}
	}
	if code := printAsk("lighting.set", req, 30*time.Second, io.Discard, stderr); code != 0 {
		return code
	}
	if *save {
		return printAsk("lighting.save", map[string]any{"device": *device, "accept": *accept}, 2*time.Minute, stdout, stderr)
	}
	return printAsk("lighting.get", map[string]any{"device": *device}, 10*time.Second, stdout, stderr)
}

// changeSettings reads the panel's settings, changes them and writes them
// back, so a verb that sets one leaves the other as it was.
func changeSettings(change func(map[string]any), stdout, stderr io.Writer) int {
	res, err := ask("settings.get", map[string]any{}, 5*time.Second)
	if err != nil {
		return explain(err, stderr)
	}
	var s map[string]any
	if err := json.Unmarshal(res, &s); err != nil || s == nil {
		s = map[string]any{}
	}
	change(s)
	return printAsk("settings.set", s, 15*time.Second, stdout, stderr)
}

// runApps turns per-app profiles on or off, or lists the rules.
func runApps(args []string, stdout, stderr io.Writer) int {
	if len(args) != 1 {
		fmt.Fprintln(stderr, "usage: logimarchy apps on|off|list")
		return 2
	}
	switch args[0] {
	case "on", "off":
		on := args[0] == "on"
		return changeSettings(func(s map[string]any) { s["perApp"] = on }, stdout, stderr)
	case "list":
		return printAsk("apps.get", map[string]any{}, 10*time.Second, stdout, stderr)
	}
	fmt.Fprintln(stderr, "usage: logimarchy apps on|off|list")
	return 2
}

// runBar says what the bar shows beside the G.
func runBar(args []string, stdout, stderr io.Writer) int {
	if len(args) != 1 || (args[0] != "dpi" && args[0] != "profile" && args[0] != "icon") {
		fmt.Fprintln(stderr, "usage: logimarchy bar dpi|profile|icon")
		return 2
	}
	return changeSettings(func(s map[string]any) { s["bar"] = args[0] }, stdout, stderr)
}

// runBackups lists the mouse's backups, newest first.
func runBackups(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("backups", flag.ContinueOnError)
	fs.SetOutput(stderr)
	device := fs.String("device", "", "the device key from status; the first mouse when empty")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	return askAndPrint("mouse.backups", map[string]any{}, *device, 10*time.Second, stdout, stderr)
}

// runRestore puts one of the mouse's backups back, after a backup of the
// memory as it is.
func runRestore(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("restore", flag.ContinueOnError)
	fs.SetOutput(stderr)
	device := fs.String("device", "", "the device key from status; the first mouse when empty")
	accept := fs.Bool("accept", false, "write even though this layout is not verified on hardware yet")
	name, ok := oneArg(fs, args, "NAME [--device KEY] [--accept]", stderr)
	if !ok {
		return 2
	}
	return askAndPrint("mouse.restore", map[string]any{"backup": name, "accept": *accept}, *device, 3*time.Minute, stdout, stderr)
}

// runUndo takes back the last change to the mouse's memory.
func runUndo(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("undo", flag.ContinueOnError)
	fs.SetOutput(stderr)
	device := fs.String("device", "", "the device key from status; the first mouse when empty")
	accept := fs.Bool("accept", false, "write even though this layout is not verified on hardware yet")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	return askAndPrint("mouse.undo", map[string]any{"accept": *accept}, *device, 3*time.Minute, stdout, stderr)
}
