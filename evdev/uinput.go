package evdev

import (
	"errors"
	"sync"
	"syscall"
	"unsafe"
)

// UinputPath is the kernel's virtual input device.
const UinputPath = "/dev/uinput"

// ioctl numbers from linux/uinput.h, for a 64-bit kernel: _IOW('U', 100,
// int), _IOW('U', 101, int), _IOW('U', 3, struct uinput_setup), _IO('U', 1)
// and _IO('U', 2).
const (
	uiSetEvBit   = 0x40045564
	uiSetKeyBit  = 0x40045565
	uiDevSetup   = 0x405c5503
	uiDevCreate  = 0x5501
	uiDevDestroy = 0x5502

	busVirtual = 0x06
)

// inputID and uinputSetup mirror struct input_id and struct uinput_setup.
type inputID struct {
	Bustype, Vendor, Product, Version uint16
}

type uinputSetup struct {
	ID           inputID
	Name         [80]byte
	FFEffectsMax uint32
}

// Keyboard is a virtual keyboard. It declares every key below the mouse
// buttons, so the desktop takes it for a plain keyboard and maps its keys
// through the layout it uses for every other one.
type Keyboard struct {
	mu sync.Mutex
	fd int
}

// NewKeyboard creates a virtual keyboard called name on the uinput node at
// path. It does not say it is a Logitech device, so MouseKeys never lists
// it and a macro that types F13 cannot start itself.
func NewKeyboard(path, name string) (*Keyboard, error) {
	fd, err := openNode(path, syscall.O_WRONLY)
	if err != nil {
		return nil, err
	}
	fail := func(err error) (*Keyboard, error) {
		syscall.Close(fd)
		return nil, err
	}
	if err := ioctl(fd, uiSetEvBit, EvKey); err != nil {
		return fail(err)
	}
	// Codes from 256 up are mouse and joystick buttons; declaring them would
	// make the device look like a pointer too.
	for code := 1; code < 256; code++ {
		if err := ioctl(fd, uiSetKeyBit, uintptr(code)); err != nil {
			return fail(err)
		}
	}
	setup := uinputSetup{ID: inputID{Bustype: busVirtual, Version: 1}}
	copy(setup.Name[:len(setup.Name)-1], name)
	if err := ioctl(fd, uiDevSetup, uintptr(unsafe.Pointer(&setup))); err != nil {
		return fail(err)
	}
	if err := ioctl(fd, uiDevCreate, 0); err != nil {
		return fail(err)
	}
	return &Keyboard{fd: fd}, nil
}

func ioctl(fd int, req, arg uintptr) error {
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), req, arg)
	if errno != 0 {
		return errno
	}
	return nil
}

// ErrClosed is returned by a Keyboard that was closed.
var ErrClosed = errors.New("evdev: the virtual keyboard is closed")

// Key presses or releases one key, as one report.
func (k *Keyboard) Key(code uint16, down bool) error {
	v := int32(0)
	if down {
		v = 1
	}
	b := Encode(Event{Type: EvKey, Code: code, Value: v}, Event{Type: EvSyn, Code: SynReport})
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.fd < 0 {
		return ErrClosed
	}
	for len(b) > 0 {
		n, err := syscall.Write(k.fd, b)
		if err == syscall.EINTR {
			continue
		}
		if err != nil {
			return err
		}
		b = b[n:]
	}
	return nil
}

// Close removes the virtual keyboard.
func (k *Keyboard) Close() error {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.fd < 0 {
		return nil
	}
	ioctl(k.fd, uiDevDestroy, 0)
	err := syscall.Close(k.fd)
	k.fd = -1
	return err
}
