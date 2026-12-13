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
// into either.
package udev

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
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

// Grant is what adding one device takes: one rule file, and the command
// that writes it and applies it to the device's node.
type Grant struct {
	// File is the rule file's path.
	File string `json:"file"`
	// Rule is the file's content.
	Rule string `json:"rule"`
	// Command writes the file, has udev read it again and applies it to
	// the node. It is one line, to be pasted into a terminal.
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
// interface, stay closed. A receiver's rule also leaves out the nodes the
// kernel makes for the devices paired with it, which carry their input. A
// Bluetooth device has a single interface, which its rule names by vendor
// and product.
func For(n hidraw.Node, dir string) (Grant, error) {
	if n.Vendor != hidraw.VendorLogitech {
		return Grant{}, fmt.Errorf("%s is not a Logitech device", n.ID())
	}
	num, err := nodeNumber(n.Name)
	if err != nil {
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
			// A paired device's node sits under the receiver's HID device,
			// so two HID devices come before its hidraw directory; the
			// receiver's own node has its USB interface there instead.
			match += fmt.Sprintf(`, DEVPATH!="*/????:%04X:????.????/????:%04X:????.????/hidraw/*"`, n.Vendor, n.Vendor)
		} else {
			lines = append(lines, fmt.Sprintf("# Logimarchy: %04x:%04x, its HID++ interface %02x only.", n.Vendor, n.Product, n.Interface))
		}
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
	g.Command = fmt.Sprintf("printf '%%s\\n' %s | sudo tee %s >/dev/null && sudo udevadm control --reload-rules && sudo udevadm trigger --action=add /sys/class/hidraw/hidraw%d",
		strings.Join(quoted, " "), g.File, num)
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
// out and refreshes access on every Logitech node, so that only the devices
// added one by one stay open.
type Legacy struct {
	File    string `json:"file"`
	Command string `json:"command"`
}

// FindLegacy reports the old rule in dir (normally Dir), or nil when it is
// not there. nodes are the names of every Logitech hidraw node, HID++ or
// not, as hidraw.NodesOf lists them: the old rule gave each an access list,
// which stays on a node until its device goes away, so the command clears
// them and has udev apply the rules that remain, which open the devices
// added again. A name that is not a hidraw node is left out.
func FindLegacy(dir string, nodes []string) *Legacy {
	file := filepath.Join(dir, LegacyFile)
	if _, err := os.Stat(file); err != nil {
		return nil
	}
	var devs, syspaths []string
	for _, name := range nodes {
		num, err := nodeNumber(name)
		if err != nil {
			continue
		}
		devs = append(devs, fmt.Sprintf("/dev/hidraw%d", num))
		syspaths = append(syspaths, fmt.Sprintf("/sys/class/hidraw/hidraw%d", num))
	}
	cmd := fmt.Sprintf("sudo rm %s && sudo udevadm control --reload-rules", file)
	if len(devs) > 0 {
		cmd += fmt.Sprintf(" && sudo setfacl -b %s && sudo udevadm trigger --action=add %s",
			strings.Join(devs, " "), strings.Join(syspaths, " "))
	}
	return &Legacy{File: file, Command: cmd}
}
