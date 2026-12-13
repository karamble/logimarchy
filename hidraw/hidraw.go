// Package hidraw finds Logitech HID++ interfaces under /sys/class/hidraw and
// opens them.
//
// A Logitech device exposes several hidraw nodes, one per USB interface, and
// only one of them carries HID++. The order of the nodes says nothing about
// which, so the report descriptor decides: the HID++ interface declares the
// long report 0x11 under a vendor usage page. Mice also declare the short
// report 0x10; G keyboards declare the 64-byte report 0x12 and no short one.
//
// The descriptor parser follows omalogi's (src/hidraw.rs, MIT OR Apache-2.0,
// copyright 2026 elberacasa), extended to the 0x12 report and to any vendor
// page rather than 0xFF00 alone, because keyboards use 0xFF43.
package hidraw

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"syscall"
)

// hidDir matches the name of a HID device in sysfs, such as
// 0003:046D:C539.0005.
var hidDir = regexp.MustCompile(`^[0-9A-F]{4}:[0-9A-F]{4}:[0-9A-F]{4}\.[0-9A-F]{4}$`)

// SysfsClass is where the kernel lists hidraw nodes.
const SysfsClass = "/sys/class/hidraw"

// VendorLogitech is Logitech's USB vendor id.
const VendorLogitech = 0x046d

// Bus types from HID_ID.
const (
	BusUSB       = 0x0003
	BusBluetooth = 0x0005
)

// HID++ report ids.
const (
	ReportShort    = 0x10
	ReportLong     = 0x11
	ReportVeryLong = 0x12
)

// Reports says which HID++ reports a descriptor declares under a vendor page.
type Reports struct {
	Short    bool `json:"short"`
	Long     bool `json:"long"`
	VeryLong bool `json:"veryLong"`
}

// HIDPP reports whether the interface speaks HID++ at all. The long report is
// the one every HID++ interface has.
func (r Reports) HIDPP() bool { return r.Long }

// ParseDescriptor walks a report descriptor's items, tracking the usage page,
// and reports which HID++ report ids appear under a vendor-defined page
// (0xFF00 to 0xFFFF). Long items are skipped; Push and Pop are not tracked,
// which HID++ descriptors do not use.
func ParseDescriptor(d []byte) Reports {
	const (
		longItem  = 0xFE
		usagePage = 0x04
		reportID  = 0x84
	)
	var r Reports
	page := uint32(0)
	for i := 0; i < len(d); {
		prefix := d[i]
		if prefix == longItem {
			if i+1 >= len(d) {
				break
			}
			i += 3 + int(d[i+1])
			continue
		}
		size := int(prefix & 0x03)
		if size == 3 {
			size = 4
		}
		if i+1+size > len(d) {
			break
		}
		value := uint32(0)
		for j := size - 1; j >= 0; j-- {
			value = value<<8 | uint32(d[i+1+j])
		}
		switch prefix & 0xFC {
		case usagePage:
			page = value
		case reportID:
			if page >= 0xFF00 && page <= 0xFFFF {
				switch value {
				case ReportShort:
					r.Short = true
				case ReportLong:
					r.Long = true
				case ReportVeryLong:
					r.VeryLong = true
				}
			}
		}
		i += 1 + size
	}
	return r
}

// Node is one hidraw interface of a Logitech device.
type Node struct {
	Name    string `json:"node"`
	Path    string `json:"path"`
	USBID   string `json:"id"`
	Bus     uint16 `json:"bus"`
	Vendor  uint16 `json:"-"`
	Product uint16 `json:"-"`
	HIDName string `json:"hidName"`
	Phys    string `json:"phys,omitempty"`
	Driver  string `json:"driver,omitempty"`
	// Interface is the USB interface the node belongs to, as its
	// bInterfaceNumber in sysfs says, or -1 for a node that is not on a
	// USB interface, such as a Bluetooth device's.
	Interface int     `json:"interface"`
	Reports   Reports `json:"reports"`
	// Receiver marks a receiver, LIGHTSPEED, Unifying or Bolt, which speaks
	// HID++ 1.0 itself and carries the devices paired with it, each in a
	// slot.
	Receiver bool `json:"receiver,omitempty"`
	// Slot is a wireless device's slot on the receiver whose node this is,
	// 1 to 6, or 0 for a device on a node of its own.
	Slot byte `json:"slot,omitempty"`
	// Paired marks a node the kernel's receiver driver made for a device
	// paired with a receiver, under the receiver's HID device. Such a
	// device is reached through the receiver, so Scan leaves these out.
	Paired bool `json:"paired,omitempty"`
}

// receivers are the receivers this program lists the slots of, by product
// id, from OpenLogi's device registry (crates/openlogi-device-registry/src/
// receiver.rs, MIT OR Apache-2.0), cross-checked against Solaar. LIGHTSPEED,
// Unifying, the Nano receivers built like Unifying ones, and Bolt all have
// the same notification register, answer the same request for their slots
// and report each slot the same way; a Bolt link says so in its protocol
// byte, 0x10.
var receivers = map[uint16]string{
	0xc52b: "Unifying receiver",
	0xc532: "Unifying receiver",
	0xc534: "Nano receiver",
	0xc537: "Nano receiver",
	0xc539: "LIGHTSPEED receiver",
	0xc53a: "POWERPLAY receiver",
	0xc53d: "LIGHTSPEED receiver",
	0xc53f: "LIGHTSPEED nano receiver",
	0xc541: "LIGHTSPEED receiver",
	0xc547: "LIGHTSPEED receiver",
	0xc548: "Bolt receiver",
	0xc54d: "LIGHTSPEED receiver",
}

// InSlot is the node a device paired with the receiver n is known by: the
// receiver's node, with the device's own wireless product id and its slot.
func (n Node) InSlot(slot byte, wpid uint16) Node {
	n.Receiver = false
	n.Slot = slot
	n.Product = wpid
	n.USBID = fmt.Sprintf("%04x:%04x", n.Vendor, wpid)
	return n
}

// IsReceiver reports whether a Logitech product is a receiver.
func IsReceiver(product uint16) bool {
	_, ok := receivers[product]
	return ok
}

// ReceiverName names a receiver, such as "Bolt receiver", or says "" for a
// product that is none.
func ReceiverName(product uint16) string { return receivers[product] }

// ID formats the node's vendor and product the way lsusb does.
func (n Node) ID() string { return fmt.Sprintf("%04x:%04x", n.Vendor, n.Product) }

// Scan lists the Logitech hidraw nodes under classDir (normally SysfsClass)
// whose descriptors declare HID++, sorted by node name. A node that vanishes
// or cannot be read while scanning is skipped, since devices come and go.
func Scan(classDir string) ([]Node, error) {
	entries, err := os.ReadDir(classDir)
	if err != nil {
		return nil, err
	}
	var nodes []Node
	for _, e := range entries {
		n, ok := readNode(classDir, e.Name())
		if !ok || n.Paired || n.Vendor != VendorLogitech || !n.Reports.HIDPP() {
			continue
		}
		n.Receiver = IsReceiver(n.Product)
		nodes = append(nodes, n)
	}
	sort.Slice(nodes, func(i, j int) bool { return nodeNumber(nodes[i].Name) < nodeNumber(nodes[j].Name) })
	return nodes, nil
}

// Every lists every hidraw node under classDir whose device is the
// vendor's, sorted by number: every interface, HID++ or not, and the nodes
// made for paired devices, marked Paired. It is for telling which of them
// the user may open, not for talking to them.
func Every(classDir string, vendor uint16) []Node {
	entries, err := os.ReadDir(classDir)
	if err != nil {
		return nil
	}
	var nodes []Node
	for _, e := range entries {
		n, ok := readNode(classDir, e.Name())
		if !ok || n.Vendor != vendor {
			continue
		}
		n.Receiver = !n.Paired && IsReceiver(n.Product)
		nodes = append(nodes, n)
	}
	sort.Slice(nodes, func(i, j int) bool { return nodeNumber(nodes[i].Name) < nodeNumber(nodes[j].Name) })
	return nodes
}

func nodeNumber(name string) int {
	n, err := strconv.Atoi(strings.TrimPrefix(name, "hidraw"))
	if err != nil {
		return 1 << 30
	}
	return n
}

func readNode(classDir, name string) (Node, bool) {
	dev := filepath.Join(classDir, name, "device")
	n := Node{Name: name, Path: filepath.Join("/dev", name), Interface: -1}
	if real, err := filepath.EvalSymlinks(dev); err == nil {
		parent := filepath.Dir(real)
		// The kernel's receiver driver gives each paired device a HID
		// device of its own, under the receiver's.
		if hidDir.MatchString(filepath.Base(parent)) {
			n.Paired = true
		} else {
			n.Interface = interfaceNumber(parent)
		}
	}
	uevent, err := os.ReadFile(filepath.Join(dev, "uevent"))
	if err != nil {
		return Node{}, false
	}
	if !parseUevent(string(uevent), &n) {
		return Node{}, false
	}
	desc, err := os.ReadFile(filepath.Join(dev, "report_descriptor"))
	if err != nil {
		return Node{}, false
	}
	n.Reports = ParseDescriptor(desc)
	if target, err := os.Readlink(filepath.Join(dev, "driver")); err == nil {
		n.Driver = filepath.Base(target)
	}
	return n, true
}

// interfaceNumber reads the bInterfaceNumber of the USB interface at dir,
// which sysfs writes as two hex digits, or says -1 when dir is not a USB
// interface or the value does not parse.
func interfaceNumber(dir string) int {
	b, err := os.ReadFile(filepath.Join(dir, "bInterfaceNumber"))
	if err != nil {
		return -1
	}
	v, err := strconv.ParseUint(strings.TrimSpace(string(b)), 16, 8)
	if err != nil {
		return -1
	}
	return int(v)
}

// parseUevent fills the bus, ids and names from a hidraw parent's uevent,
// whose HID_ID reads like 0003:0000046D:0000C08B.
func parseUevent(text string, n *Node) bool {
	found := false
	for line := range strings.SplitSeq(text, "\n") {
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		switch key {
		case "HID_ID":
			parts := strings.Split(value, ":")
			if len(parts) != 3 {
				return false
			}
			var ids [3]uint64
			for i, p := range parts {
				v, err := strconv.ParseUint(p, 16, 32)
				if err != nil || v > 0xFFFF {
					return false
				}
				ids[i] = v
			}
			n.Bus, n.Vendor, n.Product = uint16(ids[0]), uint16(ids[1]), uint16(ids[2])
			n.USBID = n.ID()
			found = true
		case "HID_NAME":
			n.HIDName = value
		case "HID_PHYS":
			n.Phys = value
		}
	}
	return found
}

// AccessError explains a node the user may not open, which on a fresh
// install means the udev rule is missing.
type AccessError struct {
	Path string
	Err  error
}

func (e *AccessError) Error() string {
	return fmt.Sprintf("%s: %v (the udev rule that grants access is missing or not applied yet; see docs/device-access.md)", e.Path, e.Err)
}

func (e *AccessError) Unwrap() error { return e.Err }

// Open opens a hidraw node for reading and writing. The descriptor is set
// non-blocking, which lets the runtime poll it, so reads honour deadlines and
// a Close from another goroutine wakes a blocked Read.
func Open(path string) (*os.File, error) {
	fd, err := syscall.Open(path, syscall.O_RDWR|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if err != nil {
		if errors.Is(err, fs.ErrPermission) {
			return nil, &AccessError{Path: path, Err: err}
		}
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	return os.NewFile(uintptr(fd), path), nil
}

// CanOpen reports whether the user may open path for reading and writing,
// without opening it.
func CanOpen(path string) error {
	err := syscall.Access(path, 0x2|0x4) // W_OK | R_OK
	if err != nil && errors.Is(err, fs.ErrPermission) {
		return &AccessError{Path: path, Err: err}
	}
	return err
}
