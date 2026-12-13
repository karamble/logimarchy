// Package hidpp speaks Logitech's HID++ 2.0 protocol over a hidraw node.
//
// A request is one report: a report id, a device index, a feature index, a
// byte holding the function and a software id, then the parameters. The
// device answers with a report carrying the same feature index and that same
// byte, or with an error report. Every program that opens the node sees every
// report, which is why replies are matched on all of feature, function and
// software id, and why another program's traffic must never be mistaken for
// ours or for a failure of ours.
//
// Callers name features by their id, never by index. The index is looked up
// through the root feature once and cached, and every call is checked against
// an allowlist of features and functions first, so nothing outside it, such
// as a firmware update feature, can ever be sent.
//
// The request path is a rewrite of logirgb's hidpp/device.go (MIT, copyright
// 2026 Maurits van der Schee): one reader goroutine instead of polling inside
// each call, the 64-byte report keyboards need, contexts and busy retries.
package hidpp

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"sync"
	"time"

	"github.com/karamble/logimarchy/hidraw"
)

// DeviceDirect addresses a device connected straight over USB or Bluetooth
// rather than through a receiver.
const DeviceDirect = 0xFF

// Software ids this program uses. They avoid those known in use elsewhere:
// the kernel (1), OpenRGB (7), libratbag (8), and the 0xA to 0xF range of
// G HUB, Solaar's usual picks, omalogi and logirgb. Solaar cycles through
// most values, so the id alone cannot rule out a clash; matching on feature
// and function as well is what makes a clash harmless.
const (
	SoftwareIDDaemon = 0x5
	SoftwareIDCLI    = 0x6
)

// DefaultTimeout bounds one request when the context sets no earlier
// deadline.
const DefaultTimeout = 2 * time.Second

// Report sizes.
const (
	shortLen    = 7
	longLen     = 20
	veryLongLen = 64
)

// Error is a HID++ 2.0 error reply.
type Error struct {
	Feature  uint16
	Function byte
	Code     byte
}

// HID++ 2.0 error codes.
const (
	ErrCodeUnknown         = 0x01
	ErrCodeInvalidArgument = 0x02
	ErrCodeOutOfRange      = 0x03
	ErrCodeHardware        = 0x04
	ErrCodeInternal        = 0x05
	ErrCodeInvalidFeature  = 0x06
	ErrCodeInvalidFunction = 0x07
	ErrCodeBusy            = 0x08
	ErrCodeUnsupported     = 0x09
)

var errorNames = map[byte]string{
	ErrCodeUnknown:         "unknown",
	ErrCodeInvalidArgument: "invalid argument",
	ErrCodeOutOfRange:      "out of range",
	ErrCodeHardware:        "hardware error",
	ErrCodeInternal:        "logitech internal",
	ErrCodeInvalidFeature:  "invalid feature index",
	ErrCodeInvalidFunction: "invalid function",
	ErrCodeBusy:            "busy",
	ErrCodeUnsupported:     "unsupported",
}

func (e *Error) Error() string {
	name, ok := errorNames[e.Code]
	if !ok {
		name = fmt.Sprintf("error 0x%02x", e.Code)
	}
	return fmt.Sprintf("hid++ feature 0x%04x function %d: %s", e.Feature, e.Function, name)
}

// Error10 is a HID++ 1.0 error reply, which a receiver sends when it is asked
// a HID++ 2.0 question.
type Error10 struct {
	Code byte
}

func (e *Error10) Error() string { return fmt.Sprintf("hid++ 1.0 error 0x%02x", e.Code) }

// ErrTimeout means the device did not answer in time.
var ErrTimeout = errors.New("hid++: the device did not answer")

// ErrNotSupported means the device has no such feature.
var ErrNotSupported = errors.New("hid++: the device does not have this feature")

// ErrClosed means the device was closed or went away.
var ErrClosed = errors.New("hid++: the device is closed")

// NotAllowedError is returned before anything is sent when a call is not on
// the device's allowlist.
type NotAllowedError struct {
	Feature  uint16
	Function byte
}

func (e *NotAllowedError) Error() string {
	return fmt.Sprintf("hid++: feature 0x%04x function %d is not on the allowlist", e.Feature, e.Function)
}

// Notification is a report the device sent on its own, with software id 0.
type Notification struct {
	FeatureIndex byte
	Function     byte
	Params       []byte
}

// Transport carries whole reports: one Write sends one report, one Read
// returns one. A hidraw file does exactly this.
type Transport interface {
	Read(p []byte) (int, error)
	Write(p []byte) (int, error)
	Close() error
}

// Options configure a Device.
type Options struct {
	// Index is the device index: DeviceDirect for a device on its own
	// cable, or a receiver itself, 1 to 6 for a device behind a receiver.
	Index byte
	// SoftwareID tags this program's requests, 1 to 15.
	SoftwareID byte
	// Allow lists the calls this device may receive.
	Allow Allowlist
	// Registers lists the HID++ 1.0 registers this device may have written,
	// as a receiver's notification flags. Reading a register is always
	// allowed.
	Registers []byte
	// Timeout overrides DefaultTimeout.
	Timeout time.Duration
}

// Bus is one hidraw node and the HID++ devices that answer on it: a device
// on its own cable, or a receiver and the devices paired with it, each at
// its own index. One goroutine reads the node and hands each report to the
// device it is addressed to; a receiver's reports that a paired device
// connected or went away arrive on Links.
type Bus struct {
	t       Transport
	reports hidraw.Reports

	wmu sync.Mutex // one report written at a time

	mu      sync.Mutex
	devices map[*Device]struct{}
	readErr error

	links chan Link
	done  chan struct{}
}

// Link is a receiver's report about the device in one of its slots: HID++
// 1.0 notification 0x41, sent when the device connects or goes away and for
// every paired slot when asked. The layout follows OpenLogi's
// openlogi-hidpp receiver/unifying.rs (MIT OR Apache-2.0) and Solaar.
type Link struct {
	Slot     byte
	Protocol byte
	// Info holds the device kind in its low four bits; bit 6 is set while
	// the link is down.
	Info byte
	// WPID is the device's wireless product id.
	WPID uint16
}

// Online reports whether the device is connected.
func (l Link) Online() bool { return l.Info&0x40 == 0 }

// Kind is the HID++ 1.0 device type: 1 keyboard, 2 mouse, and so on.
func (l Link) Kind() byte { return l.Info & 0x0F }

// HID++ 1.0 sub-ids.
const (
	subSetRegister   = 0x80
	subGetRegister   = 0x81
	subDeviceLost    = 0x40
	subDeviceArrival = 0x41
	subError10       = 0x8F
	subError20       = 0xFF
	maxReceiverSlots = 6
)

// NewBus starts reading t, whose interface declares reports.
func NewBus(t Transport, reports hidraw.Reports) *Bus {
	b := &Bus{
		t:       t,
		reports: reports,
		devices: map[*Device]struct{}{},
		links:   make(chan Link, 16),
		done:    make(chan struct{}),
	}
	go b.readLoop()
	return b
}

// OpenBus opens the hidraw node and starts a bus on it.
func OpenBus(node hidraw.Node) (*Bus, error) {
	f, err := hidraw.Open(node.Path)
	if err != nil {
		return nil, err
	}
	return NewBus(f, node.Reports), nil
}

// Device attaches a device at opts.Index to the bus.
func (b *Bus) Device(opts Options) *Device {
	if opts.SoftwareID == 0 || opts.SoftwareID > 0x0F {
		opts.SoftwareID = SoftwareIDCLI
	}
	if opts.Index == 0 {
		opts.Index = DeviceDirect
	}
	if opts.Timeout <= 0 {
		opts.Timeout = DefaultTimeout
	}
	d := &Device{
		bus:       b,
		index:     opts.Index,
		swid:      opts.SoftwareID,
		allow:     opts.Allow,
		registers: opts.Registers,
		timeout:   opts.Timeout,
		features:  map[uint16]byte{FeatureRoot: 0},
		notes:     make(chan Notification, 64),
		done:      make(chan struct{}),
	}
	b.mu.Lock()
	if b.readErr != nil {
		err := b.readErr
		b.mu.Unlock()
		d.finish(err)
		return d
	}
	b.devices[d] = struct{}{}
	b.mu.Unlock()
	return d
}

// Links delivers a receiver's reports about its slots. When nobody reads
// them they are dropped.
func (b *Bus) Links() <-chan Link { return b.links }

// Done is closed when the bus stops.
func (b *Bus) Done() <-chan struct{} { return b.done }

// Close closes the node, which stops every device on it.
func (b *Bus) Close() error {
	err := b.t.Close()
	<-b.done
	return err
}

func (b *Bus) write(frame []byte) error {
	b.wmu.Lock()
	defer b.wmu.Unlock()
	_, err := b.t.Write(frame)
	return err
}

func (b *Bus) readLoop() {
	defer close(b.done)
	buf := make([]byte, veryLongLen)
	for {
		n, err := b.t.Read(buf)
		if err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, io.ErrClosedPipe) {
				err = ErrClosed
			}
			b.mu.Lock()
			b.readErr = err
			devices := b.devices
			b.devices = map[*Device]struct{}{}
			b.mu.Unlock()
			for d := range devices {
				d.finish(err)
			}
			close(b.links)
			return
		}
		msg := make([]byte, n)
		copy(msg, buf[:n])
		if l, ok := parseLink(msg); ok {
			select {
			case b.links <- l:
			default:
			}
			continue
		}
		b.mu.Lock()
		devices := make([]*Device, 0, len(b.devices))
		for d := range b.devices {
			devices = append(devices, d)
		}
		b.mu.Unlock()
		for _, d := range devices {
			d.route(msg)
		}
	}
}

// parseLink reads a receiver's connection report: a short report from a
// slot, 1 to 6, with sub-id 0x41, or 0x40 for a device that went away.
func parseLink(msg []byte) (Link, bool) {
	if len(msg) < 7 || msg[0] != hidraw.ReportShort || msg[1] < 1 || msg[1] > maxReceiverSlots {
		return Link{}, false
	}
	switch msg[2] {
	case subDeviceArrival:
		return Link{Slot: msg[1], Protocol: msg[3], Info: msg[4], WPID: uint16(msg[6])<<8 | uint16(msg[5])}, true
	case subDeviceLost:
		return Link{Slot: msg[1], Info: 0x40}, true
	}
	return Link{}, false
}

func (b *Bus) detach(d *Device) {
	b.mu.Lock()
	delete(b.devices, d)
	b.mu.Unlock()
	d.finish(ErrClosed)
}

// Device is one HID++ device on a bus.
type Device struct {
	bus       *Bus
	owned     bool // closing the device closes the bus
	index     byte
	swid      byte
	allow     Allowlist
	registers []byte
	timeout   time.Duration

	callMu sync.Mutex // one request in flight at a time

	mu       sync.Mutex
	waiter   *waiter
	features map[uint16]byte
	readErr  error
	finished bool

	notes chan Notification
	done  chan struct{}
}

type waiter struct {
	// b2 and b3 are the bytes a reply carries after the device index: the
	// feature index and the function with software id, or for a HID++ 1.0
	// register the sub-id and the register.
	b2, b3 byte
	ch     chan result
}

type result struct {
	params []byte
	err    error
}

// New starts a device on t, whose interface declares reports, as the only
// device on its own bus: one on its own cable.
func New(t Transport, reports hidraw.Reports, opts Options) *Device {
	d := NewBus(t, reports).Device(opts)
	d.owned = true
	return d
}

// Open opens the hidraw node and starts a device on it.
func Open(node hidraw.Node, opts Options) (*Device, error) {
	f, err := hidraw.Open(node.Path)
	if err != nil {
		return nil, err
	}
	return New(f, node.Reports, opts), nil
}

// Index is the device's index on its bus.
func (d *Device) Index() byte { return d.index }

// Close stops the device. A device on its own bus closes the node; one
// behind a receiver only leaves the bus.
func (d *Device) Close() error {
	if d.owned {
		return d.bus.Close()
	}
	d.bus.detach(d)
	return nil
}

// Notifications delivers what the device reports on its own. When nobody
// reads them they are dropped, so a slow reader cannot stall replies.
func (d *Device) Notifications() <-chan Notification { return d.notes }

// Done is closed when the device stops: after Close, or when its node went
// away.
func (d *Device) Done() <-chan struct{} { return d.done }

// Err says why the device stopped, once Done is closed.
func (d *Device) Err() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.readErr
}

// finish stops the device once: a request waiting fails with err, and the
// notifications and done channels close.
func (d *Device) finish(err error) {
	d.mu.Lock()
	if d.finished {
		d.mu.Unlock()
		return
	}
	d.finished = true
	d.readErr = err
	w := d.waiter
	d.waiter = nil
	close(d.notes)
	close(d.done)
	d.mu.Unlock()
	if w != nil {
		w.ch <- result{err: err}
	}
}

// route hands a report to the request waiting for it, or to the
// notification channel, or drops it as another device's or another
// program's traffic.
func (d *Device) route(msg []byte) {
	if len(msg) < 4 {
		return
	}
	switch msg[0] {
	case hidraw.ReportShort, hidraw.ReportLong, hidraw.ReportVeryLong:
	default:
		return
	}
	// Some Bluetooth devices answer requests sent to 0xFF from index 0.
	if msg[1] != d.index && !(d.index == DeviceDirect && msg[1] == 0x00) {
		return
	}

	d.mu.Lock()
	if d.finished {
		d.mu.Unlock()
		return
	}
	w := d.waiter
	var r *result
	if w != nil {
		switch {
		case msg[2] == subError20 && len(msg) > 5 && msg[3] == w.b2 && msg[4] == w.b3:
			r = &result{err: &Error{Function: w.b3 >> 4, Code: msg[5]}}
		case msg[2] == subError10 && len(msg) > 5 && msg[3] == w.b2 && msg[4] == w.b3:
			r = &result{err: &Error10{Code: msg[5]}}
		case msg[2] == w.b2 && msg[3] == w.b3:
			r = &result{params: msg[4:]}
		}
		if r != nil {
			d.waiter = nil
		}
	}
	// A notification carries software id 0 and is not an error frame.
	if r == nil && msg[3]&0x0F == 0 && msg[2] != subError20 && msg[2] != subError10 {
		select {
		case d.notes <- Notification{FeatureIndex: msg[2], Function: msg[3] >> 4, Params: msg[4:]}:
		default:
		}
	}
	d.mu.Unlock()
	if r != nil {
		w.ch <- *r
	}
}

// frame builds the smallest report the interface accepts that fits params,
// after the device index and the two bytes b2 and b3. A keyboard interface
// without the short report gets short requests as long ones, which every
// HID++ 2.0 device accepts.
func (d *Device) frame(b2, b3 byte, params []byte) ([]byte, error) {
	var id byte
	var size int
	reports := d.bus.reports
	switch {
	case len(params) <= shortLen-4 && reports.Short:
		id, size = hidraw.ReportShort, shortLen
	case len(params) <= longLen-4 && reports.Long:
		id, size = hidraw.ReportLong, longLen
	case len(params) <= veryLongLen-4 && reports.VeryLong:
		id, size = hidraw.ReportVeryLong, veryLongLen
	default:
		return nil, fmt.Errorf("hid++: %d parameter bytes fit no report this interface declares", len(params))
	}
	f := make([]byte, size)
	f[0] = id
	f[1] = d.index
	f[2] = b2
	f[3] = b3
	copy(f[4:], params)
	return f, nil
}

// Call sends function fn of feature with params and returns the reply's
// parameter bytes. The feature's index is looked up the first time it is
// used. A busy device is asked again a few times before Call gives up.
func (d *Device) Call(ctx context.Context, feature uint16, fn byte, params ...byte) ([]byte, error) {
	if !d.allow.Permits(feature, fn) {
		return nil, &NotAllowedError{Feature: feature, Function: fn}
	}
	idx, err := d.FeatureIndex(ctx, feature)
	if err != nil {
		return nil, err
	}
	out, err := d.request(ctx, idx, fn, params)
	if e, ok := errors.AsType[*Error](err); ok {
		e.Feature = feature
	}
	return out, err
}

func (d *Device) request(ctx context.Context, featIdx, fn byte, params []byte) ([]byte, error) {
	fnsw := fn<<4 | d.swid
	frame, err := d.frame(featIdx, fnsw, params)
	if err != nil {
		return nil, err
	}
	for attempt := 0; ; attempt++ {
		out, err := d.once(ctx, featIdx, fnsw, frame)
		if e, ok := errors.AsType[*Error](err); ok && e.Code == ErrCodeBusy && attempt < 5 {
			select {
			case <-time.After(time.Duration(10*(attempt+1)) * time.Millisecond):
				continue
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		return out, err
	}
}

// RegisterError is returned before anything is sent when a register write
// is not on the device's list.
type RegisterError struct {
	Register byte
}

func (e *RegisterError) Error() string {
	return fmt.Sprintf("hid++: register 0x%02x may not be written", e.Register)
}

// ReadRegister reads a short HID++ 1.0 register, as a receiver keeps its
// settings in.
func (d *Device) ReadRegister(ctx context.Context, reg byte) ([3]byte, error) {
	frame, err := d.frame(subGetRegister, reg, nil)
	if err != nil {
		return [3]byte{}, err
	}
	out, err := d.once(ctx, subGetRegister, reg, frame)
	var v [3]byte
	copy(v[:], out)
	return v, err
}

// WriteRegister writes a short HID++ 1.0 register, if Options.Registers
// lists it.
func (d *Device) WriteRegister(ctx context.Context, reg byte, v [3]byte) error {
	if !slices.Contains(d.registers, reg) {
		return &RegisterError{Register: reg}
	}
	frame, err := d.frame(subSetRegister, reg, v[:])
	if err != nil {
		return err
	}
	_, err = d.once(ctx, subSetRegister, reg, frame)
	return err
}

func (d *Device) once(ctx context.Context, b2, b3 byte, frame []byte) ([]byte, error) {
	d.callMu.Lock()
	defer d.callMu.Unlock()

	w := &waiter{b2: b2, b3: b3, ch: make(chan result, 1)}
	d.mu.Lock()
	if d.finished {
		err := d.readErr
		d.mu.Unlock()
		return nil, err
	}
	d.waiter = w
	d.mu.Unlock()
	defer func() {
		d.mu.Lock()
		if d.waiter == w {
			d.waiter = nil
		}
		d.mu.Unlock()
	}()

	if err := d.bus.write(frame); err != nil {
		return nil, fmt.Errorf("hid++: write: %w", err)
	}
	timer := time.NewTimer(d.timeout)
	defer timer.Stop()
	select {
	case r := <-w.ch:
		return r.params, r.err
	case <-timer.C:
		return nil, ErrTimeout
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
