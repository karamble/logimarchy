// Package evdev reads key presses from Linux input devices and types keys
// through a virtual keyboard, with plain system calls and no cgo.
//
// Host macros use both halves. A mouse button the profile binds to one of
// F13 to F24 sends that key from the mouse's own keyboard interface, which
// this package finds and reads. It reads without grabbing the device, so
// every key still reaches the desktop as it always did and nothing the
// program does can swallow or stick one. The macro's keys go out through a
// keyboard created on /dev/uinput.
package evdev

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io/fs"
	"math/bits"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"

	"github.com/karamble/logimarchy/hidraw"
)

// Event types and the codes host macros care about, from
// linux/input-event-codes.h.
const (
	EvSyn = 0x00
	EvKey = 0x01

	SynReport = 0

	KeyF13 = 183
	KeyF24 = 194
)

// Event is one input_event.
type Event struct {
	Type  uint16
	Code  uint16
	Value int32
}

// eventSize is sizeof(struct input_event) where time_t is 64 bits: a
// timeval of two 64-bit fields, then type, code and value.
const eventSize = 24

// SysfsClass is where the kernel lists input devices.
const SysfsClass = "/sys/class/input"

// logitech is the USB vendor id whose devices this package looks at.
const logitech = 0x046d

// Node is an input device node.
type Node struct {
	// Path is the device node, such as /dev/input/event21.
	Path string `json:"path"`
	Name string `json:"name"`
	// USBID is vendor:product, such as 046d:c08b.
	USBID string `json:"id"`
}

// MouseKeys lists the keyboard interfaces of Logitech mice: input devices
// that can send F13 where an input device of the same product, on the same
// USB device, moves a pointer. The pointer test is what keeps a keyboard
// out of the list, so the daemon never reads what is typed on one. It is
// made per product because a receiver carries a wireless keyboard and a
// wireless mouse on one USB device, as two products; and a receiver's own
// interfaces, which pass on any paired keyboard's keys, are never listed.
func MouseKeys(class string) ([]Node, error) {
	entries, err := os.ReadDir(class)
	if err != nil {
		return nil, err
	}
	var out []Node
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), "event") {
			continue
		}
		dev := filepath.Join(class, e.Name(), "device")
		vendor, err1 := readHex(filepath.Join(dev, "id", "vendor"))
		product, err2 := readHex(filepath.Join(dev, "id", "product"))
		if err1 != nil || err2 != nil || vendor != logitech || hidraw.IsReceiver(uint16(product)) {
			continue
		}
		keys, err := os.ReadFile(filepath.Join(dev, "capabilities", "key"))
		if err != nil || !HasBit(string(keys), KeyF13) {
			continue
		}
		real, err := filepath.EvalSymlinks(dev)
		if err != nil {
			continue
		}
		usb := usbDevice(real)
		if usb == "" || !hasPointer(usb, product) {
			continue
		}
		name, _ := os.ReadFile(filepath.Join(dev, "name"))
		out = append(out, Node{
			Path:  filepath.Join("/dev/input", e.Name()),
			Name:  strings.TrimSpace(string(name)),
			USBID: fmt.Sprintf("%04x:%04x", vendor, product),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, nil
}

func readHex(path string) (uint64, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	return strconv.ParseUint(strings.TrimSpace(string(b)), 16, 16)
}

// usbDevice walks up from an input device's sysfs directory to the USB
// device it belongs to, the first directory that has an idVendor file.
func usbDevice(dir string) string {
	for d := dir; d != "/" && d != "."; d = filepath.Dir(d) {
		if _, err := os.Stat(filepath.Join(d, "idVendor")); err == nil {
			return d
		}
	}
	return ""
}

// hasPointer reports whether an input device of product under a USB device
// reports relative X motion, which is what a mouse sends and a keyboard
// does not. A device behind a receiver sits one HID level deeper.
func hasPointer(usb string, product uint64) bool {
	var rels []string
	for _, depth := range []string{filepath.Join("*", "*"), filepath.Join("*", "*", "*")} {
		m, _ := filepath.Glob(filepath.Join(usb, depth, "input", "input*", "capabilities", "rel"))
		rels = append(rels, m...)
	}
	for _, r := range rels {
		input := filepath.Dir(filepath.Dir(r))
		if p, err := readHex(filepath.Join(input, "id", "product")); err != nil || p != product {
			continue
		}
		b, err := os.ReadFile(r)
		if err == nil && HasBit(string(b), 0) { // REL_X
			return true
		}
	}
	return false
}

// HasBit reads a capability bitmap the way sysfs prints it, words of the
// machine's long in hex, most significant first, and reports whether bit n
// is set.
func HasBit(bitmap string, n int) bool {
	words := strings.Fields(bitmap)
	i := n / bits.UintSize
	if i >= len(words) {
		return false
	}
	w, err := strconv.ParseUint(words[len(words)-1-i], 16, bits.UintSize)
	if err != nil {
		return false
	}
	return w>>(n%bits.UintSize)&1 == 1
}

// AccessError means the user may not open an input node. On Omarchy the
// nodes belong to the input group.
type AccessError struct {
	Path string
	Err  error
}

func (e *AccessError) Error() string {
	return fmt.Sprintf("%s: %v (host macros need the user in the input group)", e.Path, e.Err)
}

func (e *AccessError) Unwrap() error { return e.Err }

func openNode(path string, flags int) (int, error) {
	fd, err := syscall.Open(path, flags|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if err != nil {
		if errors.Is(err, fs.ErrPermission) {
			return -1, &AccessError{Path: path, Err: err}
		}
		return -1, &os.PathError{Op: "open", Path: path, Err: err}
	}
	return fd, nil
}

// Reader reads events from one input node.
type Reader struct {
	f   *os.File
	buf []byte
}

// Open opens an input node for reading. The descriptor is non-blocking so
// the runtime can poll it, and a Close from another goroutine wakes a Read
// that is waiting.
func Open(path string) (*Reader, error) {
	fd, err := openNode(path, syscall.O_RDONLY)
	if err != nil {
		return nil, err
	}
	return &Reader{f: os.NewFile(uintptr(fd), path), buf: make([]byte, 64*eventSize)}, nil
}

// Read waits for events and returns the ones that arrived.
func (r *Reader) Read() ([]Event, error) {
	n, err := r.f.Read(r.buf)
	if err != nil {
		return nil, err
	}
	return Decode(r.buf[:n]), nil
}

// Close closes the node.
func (r *Reader) Close() error { return r.f.Close() }

// Decode splits raw input_event structs into events, dropping a trailing
// partial one.
func Decode(b []byte) []Event {
	out := make([]Event, 0, len(b)/eventSize)
	for ; len(b) >= eventSize; b = b[eventSize:] {
		out = append(out, Event{
			Type:  binary.NativeEndian.Uint16(b[16:18]),
			Code:  binary.NativeEndian.Uint16(b[18:20]),
			Value: int32(binary.NativeEndian.Uint32(b[20:24])),
		})
	}
	return out
}

// Encode is the inverse of Decode, with the time left zero: the kernel
// stamps events a program writes to uinput itself.
func Encode(evs ...Event) []byte {
	b := make([]byte, len(evs)*eventSize)
	for i, ev := range evs {
		o := b[i*eventSize:]
		binary.NativeEndian.PutUint16(o[16:18], ev.Type)
		binary.NativeEndian.PutUint16(o[18:20], ev.Code)
		binary.NativeEndian.PutUint32(o[20:24], uint32(ev.Value))
	}
	return b
}
