package main

import (
	"flag"
	"fmt"
	"io"
	"time"
)

// runMacro lists the host macros or plays one. Macros live in the daemon,
// which is the one process holding the virtual keyboard, so both need it.
func runMacro(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "usage: logimarchy macro list | play NAME | store NAME --button N")
		return 2
	}
	if args[0] == "store" {
		return runMacroStore(args[1:], stdout, stderr)
	}
	var op string
	var req map[string]any
	switch {
	case args[0] == "list" && len(args) == 1:
		op, req = "macros.get", map[string]any{}
	case args[0] == "play" && len(args) == 2:
		op, req = "macros.play", map[string]any{"macro": args[1]}
	default:
		fmt.Fprintln(stderr, "usage: logimarchy macro list | play NAME | store NAME --button N")
		return 2
	}
	return printAsk(op, req, 5*time.Second, stdout, stderr)
}

// runMacroStore stores a macro in the mouse's memory, bound to a button, so
// the mouse plays it by itself.
func runMacroStore(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("macro store", flag.ContinueOnError)
	fs.SetOutput(stderr)
	device := fs.String("device", "", "the device key from status; the first mouse when empty")
	button := fs.Int("button", 0, "the button, counted from 1 as the panel shows them")
	profile := fs.Int("profile", 0, "the profile; the active one when 0")
	gshift := fs.Bool("gshift", false, "bind the button's G-Shift layer")
	accept := fs.Bool("accept", false, "write even though this layout is not verified on hardware yet")
	name, ok := oneArg(fs, args, "NAME --button N [--profile N] [--gshift] [--device KEY] [--accept]", stderr)
	if !ok {
		return 2
	}
	if *button < 1 {
		fmt.Fprintln(stderr, "logimarchy: say which button with --button, counted from 1")
		return 2
	}
	return askAndPrint("mouse.macro.store", map[string]any{
		"macro": name, "button": *button, "profile": *profile, "gshift": *gshift, "accept": *accept,
	}, *device, 3*time.Minute, stdout, stderr)
}
