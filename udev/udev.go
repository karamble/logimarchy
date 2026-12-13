// Package udev builds the rule that lets the user logged in at the seat open
// one Logitech device's HID++ interface, and nothing else of it, and the one
// line that installs that rule.
//
// Nothing here installs anything. Installing a rule needs root, and
// Logitech's interfaces are opened by no one but root until it is in place,
// so the user adds each device by hand: the panel and `logimarchy access`
// show the line, and the user reads it and runs it. Every value in a rule and
// a command is formatted from a number parsed out of sysfs, never copied
// from a string a device reports, so a device cannot put text of its own
// into either. No command names a node by its number, which can change
// between showing a command and running it, and none changes an access list
// itself: udev applies the rules, as when a device is plugged in.
package udev

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/karamble/logimarchy/hidraw"
)

// Dir is where the rules are installed.
const Dir = "/etc/udev/rules.d"

// prefix starts the name of every rule file Logimarchy asks for. The number
// sorts the files before 73-seat-late.rules, which applies the access lists:
// a tag added after it would be ignored.
const prefix = "70-logimarchy-"

// LegacyFile is the rule the guide had users install before devices were
// added one by one. It opened every Logitech hidraw interface to the user at
// the seat, so while it is in place a device not added is open anyway.
const LegacyFile = "70-logimarchy.rules"

// LegacyDirs are where the old rule may be: where the guide put it, and
// where a package would have.
var LegacyDirs = []string{Dir, "/usr/lib/udev/rules.d"}

// Grant is what adding one device takes: one rule file, and the command
// that writes it and applies it.
type Grant struct {
	// File is the rule file's path.
	File string `json:"file"`
	// Rule is the file's content.
	Rule string `json:"rule"`
	// Command writes the file, has udev read its rules again and apply
	// them to the model's hidraw nodes. It is one line, to be pasted into
	// a terminal.
	Command string `json:"command"`
	// Added is true when the file is in place already, so the device was
	// added but the rule has not reached its node yet.
	Added bool `json:"added"`
}

// For builds the grant for the HID++ node n, with the rule file in dir
// (normally Dir).
//
// A USB device's rule names its vendor, its product and the interface that
// carries HID++, so the device's other interfaces, such as a keyboard's boot
// interface, stay closed. Every USB rule also leaves out the nodes the
// kernel's receiver driver makes for the devices paired with a receiver,
// which carry their input and would otherwise match their receiver's rule.
// That condition cannot match a node whose parent is a USB interface, so it
// costs a wired device nothing, and it holds for a receiver this program
// does not know by its product id. A Bluetooth device has a single
// interface, which its rule names by vendor and product.
//
// The command applies the rule with an add event for every hidraw node of
// the model, picked by the bus, vendor and product in its device path
// rather than by node number. The event has udev apply the rules as they
// stand, as plugging the device in does, so of the model's interfaces only
// the HID++ one opens.
func For(n hidraw.Node, dir string) (Grant, error) {
	if n.Vendor != hidraw.VendorLogitech {
		return Grant{}, fmt.Errorf("%s is not a Logitech device", n.ID())
	}
	if _, err := nodeNumber(n.Name); err != nil {
		return Grant{}, err
	}
	var g Grant
	var lines []string
	switch n.Bus {
	case hidraw.BusUSB:
		if n.Interface < 0 || n.Interface > 0xFF {
			return Grant{}, fmt.Errorf("%s: the USB interface of %s is not known", n.Name, n.ID())
		}
		g.File = filepath.Join(dir, fmt.Sprintf("%s%04x-%04x.rules", prefix, n.Vendor, n.Product))
		match := fmt.Sprintf(`SUBSYSTEM=="hidraw", ENV{ID_VENDOR_ID}=="%04x", ENV{ID_MODEL_ID}=="%04x", ENV{ID_USB_INTERFACE_NUM}=="%02x"`,
			n.Vendor, n.Product, n.Interface)
		if n.Receiver {
			lines = append(lines, fmt.Sprintf("# Logimarchy: receiver %04x:%04x, its HID++ interface %02x only, not the devices paired with it.",
				n.Vendor, n.Product, n.Interface))
		} else {
			lines = append(lines, fmt.Sprintf("# Logimarchy: %04x:%04x, its HID++ interface %02x only.", n.Vendor, n.Product, n.Interface))
		}
		// A paired device's node sits under the receiver's HID device, so
		// two HID devices come before its hidraw directory; any other
		// node has its USB interface there instead.
		match += fmt.Sprintf(`, DEVPATH!="*/????:%04X:????.????/????:%04X:????.????/hidraw/*"`, n.Vendor, n.Vendor)
		lines = append(lines, match+`, TAG+="uaccess"`)
	case hidraw.BusBluetooth:
		g.File = filepath.Join(dir, fmt.Sprintf("%sbt-%04x-%04x.rules", prefix, n.Vendor, n.Product))
		lines = append(lines,
			fmt.Sprintf("# Logimarchy: %04x:%04x over Bluetooth.", n.Vendor, n.Product),
			fmt.Sprintf(`SUBSYSTEM=="hidraw", KERNELS=="%04X:%04X:%04X.*", TAG+="uaccess"`, n.Bus, n.Vendor, n.Product))
	default:
		return Grant{}, fmt.Errorf("%s: bus %04x is neither USB nor Bluetooth", n.Name, n.Bus)
	}
	g.Rule = strings.Join(lines, "\n") + "\n"
	quoted := make([]string, len(lines))
	for i, l := range lines {
		quoted[i] = "'" + l + "'"
	}
	// The device path names the bus, vendor and product of the node's HID
	// device, in capitals; quoted, so the shell does not expand the glob.
	g.Command = fmt.Sprintf("printf '%%s\\n' %s | sudo tee %s >/dev/null && sudo udevadm control --reload-rules"+
		" && sudo udevadm trigger --action=add --subsystem-match=hidraw '--property-match=DEVPATH=*/%04X:%04X:%04X.*'",
		strings.Join(quoted, " "), g.File, n.Bus, n.Vendor, n.Product)
	if _, err := os.Stat(g.File); err == nil {
		g.Added = true
	}
	return g, nil
}

// nodeNumber reads the number out of a node name such as hidraw6.
func nodeNumber(name string) (int, error) {
	digits, ok := strings.CutPrefix(name, "hidraw")
	if !ok || digits == "" || strings.TrimLeft(digits, "0123456789") != "" {
		return 0, fmt.Errorf("%q is not a hidraw node", name)
	}
	v, err := strconv.Atoi(digits)
	if err != nil {
		return 0, errors.New("node number out of range")
	}
	return v, nil
}

// Files lists the rule files in dir (normally Dir) that Logimarchy asked
// for: one per device added, and the old rule if it is still there.
func Files(dir string) []string {
	m, _ := filepath.Glob(filepath.Join(dir, "70-logimarchy*.rules"))
	sort.Strings(m)
	return m
}

// Legacy is the old rule, still in place, and the command that takes it
// out.
type Legacy struct {
	File    string `json:"file"`
	Command string `json:"command"`
}

// FindLegacy reports the old rule in the first of dirs (normally
// LegacyDirs) that has it, or nil when none does.
//
// The command removes the file and has udev read its rules again, and
// nothing more. The access the old rule gave stays on each node until its
// device is plugged in again or the machine restarts; then udev applies only
// the rules that remain. Clearing a node's access list here instead would
// also remove access other tools set up on it, which the rules udev applies
// afterwards would not put back.
func FindLegacy(dirs ...string) *Legacy {
	for _, dir := range dirs {
		file := filepath.Join(dir, LegacyFile)
		if _, err := os.Stat(file); err == nil {
			return &Legacy{File: file, Command: fmt.Sprintf("sudo rm %s && sudo udevadm control --reload-rules", file)}
		}
	}
	return nil
}

// Outdated is a device's rule file written by an earlier version, and the
// command that writes it as this version would.
type Outdated struct {
	File    string `json:"file"`
	Rule    string `json:"rule"`
	Command string `json:"command"`
}

// earlierUSBRule is the rule line versions 1.0.0 and 1.0.1 wrote for a USB
// device they did not know for a receiver: without the condition that leaves
// out the nodes of devices paired with a receiver, which such a rule opens
// when the device is one.
var earlierUSBRule = regexp.MustCompile(`^SUBSYSTEM=="hidraw", ENV\{ID_VENDOR_ID\}=="([0-9a-f]{4})", ENV\{ID_MODEL_ID\}=="([0-9a-f]{4})", ENV\{ID_USB_INTERFACE_NUM\}=="([0-9a-f]{2})", TAG\+="uaccess"$`)

// FindOutdated lists the device rule files in dir (normally Dir) that an
// earlier version wrote in a form this one does not, with the command that
// rewrites each. The new rule is built from the numbers in the old one,
// read only from a file in exactly the earlier form; a file in any other
// form, such as one edited by hand, is left alone.
func FindOutdated(dir string) []Outdated {
	var out []Outdated
	for _, file := range Files(dir) {
		name := filepath.Base(file)
		if name == LegacyFile || strings.HasPrefix(name, prefix+"bt-") {
			continue
		}
		f, err := os.Open(file)
		if err != nil {
			continue
		}
		b, err := io.ReadAll(io.LimitReader(f, 4096))
		f.Close()
		if err != nil {
			continue
		}
		lines := strings.Split(strings.TrimSpace(string(b)), "\n")
		if len(lines) != 2 || !strings.HasPrefix(lines[0], "# Logimarchy: ") {
			continue
		}
		m := earlierUSBRule.FindStringSubmatch(lines[1])
		if m == nil {
			continue
		}
		vendor, _ := strconv.ParseUint(m[1], 16, 16)
		product, _ := strconv.ParseUint(m[2], 16, 16)
		iface, _ := strconv.ParseUint(m[3], 16, 8)
		if filepath.Base(file) != fmt.Sprintf("%s%04x-%04x.rules", prefix, vendor, product) {
			continue
		}
		g, err := For(hidraw.Node{Name: "hidraw0", Bus: hidraw.BusUSB, Vendor: uint16(vendor), Product: uint16(product), Interface: int(iface)}, dir)
		if err != nil {
			continue
		}
		out = append(out, Outdated{File: g.File, Rule: g.Rule, Command: g.Command})
	}
	return out
}
