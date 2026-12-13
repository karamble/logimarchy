// Command logimarchy configures Logitech G mice and keyboards over HID++.
//
// One binary carries every role. `logimarchy daemon --stdio` is the long
// lived process the plugin's service owns; every other verb is a one-shot
// command that prints one JSON document to stdout, and reports failures as a
// single line on stderr with a non-zero exit.
package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
)

// version is stamped by the Makefile from the same VERSION the manifest
// carries.
var version = "dev"

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

const usage = `usage: logimarchy <command> [flags]

Commands print JSON on stdout, or one line on stderr and a non-zero exit
when they cannot. Those marked * need the daemon, which runs while the
plugin is enabled.

devices:
  access [--commands]
                   which Logitech interfaces can be opened, and the command
                   that adds each one not added yet
  probe [--redact] what every reachable device is and can do; reads only
  status           the daemon's view of every device, or a fresh probe without it
  watch          * the daemon's events as they happen, one per line

the mouse:
  profile N      * switch to stored profile N, for now only
  dpi STEP       * switch to DPI step STEP of the active profile, counted from 1
  check          * whether the mouse's memory can be edited safely; writes nothing
  selftest       * write a spare profile, read it back, and put every byte back
  edit --profile N [--dpi 800,1600,3200] [--default STEP] [--shift STEP] [--rate MS]
       [--only] [--activate] [--accept]
                 * edit a profile in the mouse's memory, after a check and a backup
  backup [--reason WORD]
                   save the onboard memory of every device that has one
  backups        * the mouse's backups, newest first
  restore NAME   * put one of them back, after a backup of the memory as it is
  undo           * take back the last change to the mouse's memory

lighting:
  light theme|off|#RRGGBB [--effect static|breathe|cycle|wave] [--device KEY] [--save]
                 * light one device, or every device without its own lighting

macros and apps:
  macro list     * the host macros and what they listen on
  macro play NAME
                 * play a host macro now, into the focused window
  macro store NAME --button N [--profile N] [--gshift] [--accept]
                 * store a macro in the mouse, which then plays it by itself
  apps on|off    * switch per-app profiles on or off
  apps list      * the per-app rules, and which app has the focus
  bar dpi|profile|icon
                 * what the bar shows beside the G

  daemon --stdio   serve the panel over stdin and stdout until stdin closes
  version          print the version
`

func run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	cmd := args[0]
	if cmd == "help" || cmd == "-h" || cmd == "--help" {
		fmt.Fprint(stdout, usage)
		return 0
	}
	switch cmd {
	case "daemon":
		return runDaemon(args[1:], stdin, stdout, stderr)
	case "access":
		return runAccess(args[1:], stdout, stderr)
	case "probe":
		return runProbe(args[1:], stdout, stderr)
	case "backup":
		return runBackup(args[1:], stdout, stderr)
	case "status":
		return runStatus(args[1:], stdout, stderr)
	case "watch":
		return runWatch(args[1:], stdout, stderr)
	case "check":
		return runCheck(args[1:], stdout, stderr)
	case "selftest":
		return runSelfTest(args[1:], stdout, stderr)
	case "edit":
		return runEdit(args[1:], stdout, stderr)
	case "macro":
		return runMacro(args[1:], stdout, stderr)
	case "profile":
		return runProfile(args[1:], stdout, stderr)
	case "dpi":
		return runDPI(args[1:], stdout, stderr)
	case "light":
		return runLight(args[1:], stdout, stderr)
	case "apps":
		return runApps(args[1:], stdout, stderr)
	case "bar":
		return runBar(args[1:], stdout, stderr)
	case "backups":
		return runBackups(args[1:], stdout, stderr)
	case "restore":
		return runRestore(args[1:], stdout, stderr)
	case "undo":
		return runUndo(args[1:], stdout, stderr)
	case "version":
		return printJSON(stdout, stderr, map[string]string{"version": version})
	default:
		fmt.Fprintf(stderr, "logimarchy: unknown command %q\n", cmd)
		return 2
	}
}

func printJSON(stdout, stderr io.Writer, v any) int {
	enc := json.NewEncoder(stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		fmt.Fprintf(stderr, "logimarchy: %v\n", err)
		return 1
	}
	return 0
}
