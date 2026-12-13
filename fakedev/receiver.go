package fakedev

import (
	"net"
	"sync"

	"github.com/karamble/logimarchy/hidraw"
)

// Receiver emulates a LIGHTSPEED, Unifying or Bolt receiver: it answers HID++ 1.0 register
// requests at index 0xFF, passes requests for slots 1 to 6 to the devices
// paired there, and reports slots with 0x41 notifications when asked and
// when a device connects or goes away, while its wireless notifications
// are on, as a real receiver does.
type Receiver struct {
	mu sync.Mutex
	// Flags is register 0x00, the notification flags.
	Flags [3]byte
	// Writes records every register written, as register and value.
	Writes [][4]byte
	// Protocol is the link protocol its slot reports carry: 0x04, the
	// default, for LIGHTSPEED and Unifying, 0x10 for Bolt.
	Protocol byte
	slots    map[byte]*Paired
	conn     net.Conn
	done     chan struct{}
}

// Paired is a device in a slot.
type Paired struct {
	Device *Device
	WPID   uint16
	// Kind is the HID++ 1.0 device type: 1 keyboard, 2 mouse.
	Kind   byte
	Online bool
}

// HID++ 1.0 error codes the fake receiver sends.
const (
	err10InvalidSubID   = 0x01
	err10InvalidAddress = 0x02
	err10Connect        = 0x04
	err10UnknownDevice  = 0x08
)

// NewReceiver returns a receiver with nothing paired.
func NewReceiver() *Receiver {
	return &Receiver{slots: map[byte]*Paired{}}
}

// Reports are what a receiver's HID++ interface declares.
func (r *Receiver) Reports() hidraw.Reports {
	return hidraw.Reports{Short: true, Long: true}
}

// Pair puts d in slot, online or not. The device answers at the slot's
// index from then on.
func (r *Receiver) Pair(slot byte, d *Device, wpid uint16, kind byte, online bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	d.Index = slot
	d.conn = r.conn
	r.slots[slot] = &Paired{Device: d, WPID: wpid, Kind: kind, Online: online}
}

// SetOnline connects the device in slot or takes it away, and reports it
// when the receiver's wireless notifications are on.
func (r *Receiver) SetOnline(slot byte, online bool) error {
	r.mu.Lock()
	p := r.slots[slot]
	if p == nil {
		r.mu.Unlock()
		return nil
	}
	p.Online = online
	report := r.link(slot, p)
	notify := r.Flags[1]&0x01 != 0
	r.mu.Unlock()
	if !notify {
		return nil
	}
	_, err := r.conn.Write(report)
	return err
}

// Pipe starts the receiver and returns the other end, a transport for
// hidpp.NewBus.
func (r *Receiver) Pipe() net.Conn {
	client, server := net.Pipe()
	r.mu.Lock()
	r.conn = server
	for _, p := range r.slots {
		p.Device.conn = server
	}
	r.done = make(chan struct{})
	r.mu.Unlock()
	go r.serve(server)
	return client
}

// Close stops the receiver and waits for it.
func (r *Receiver) Close() {
	if r.conn != nil {
		r.conn.Close()
		<-r.done
	}
}

func (r *Receiver) serve(conn net.Conn) {
	defer close(r.done)
	buf := make([]byte, 64)
	for {
		n, err := conn.Read(buf)
		if err != nil {
			return
		}
		req := append([]byte(nil), buf[:n]...)
		if len(req) < 4 {
			continue
		}
		for _, out := range r.answer(req) {
			if _, err := conn.Write(out); err != nil {
				return
			}
		}
	}
}

func (r *Receiver) answer(req []byte) [][]byte {
	idx := req[1]
	if idx == 0xFF {
		return r.register(req)
	}
	r.mu.Lock()
	p := r.slots[idx]
	r.mu.Unlock()
	switch {
	case p == nil:
		return [][]byte{error10(idx, req[2], req[3], err10UnknownDevice)}
	case !p.Online:
		return [][]byte{error10(idx, req[2], req[3], err10Connect)}
	}
	return p.Device.answer(req)
}

// register answers the receiver's own HID++ 1.0 requests. A HID++ 2.0
// request, which a receiver does not speak, gets invalid sub-id.
func (r *Receiver) register(req []byte) [][]byte {
	sub, reg := req[2], req[3]
	r.mu.Lock()
	defer r.mu.Unlock()
	switch {
	case sub == 0x81 && reg == 0x00:
		return [][]byte{short(0xFF, 0x81, 0x00, r.Flags[:])}
	case sub == 0x80 && reg == 0x00 && len(req) >= 7:
		copy(r.Flags[:], req[4:7])
		r.Writes = append(r.Writes, [4]byte{reg, req[4], req[5], req[6]})
		return [][]byte{short(0xFF, 0x80, 0x00, nil)}
	case sub == 0x80 && reg == 0x02 && len(req) >= 7:
		r.Writes = append(r.Writes, [4]byte{reg, req[4], req[5], req[6]})
		out := [][]byte{short(0xFF, 0x80, 0x02, nil)}
		if req[4] == 0x02 && r.Flags[1]&0x01 != 0 {
			for slot := byte(1); slot <= 6; slot++ {
				if p := r.slots[slot]; p != nil {
					out = append(out, r.link(slot, p))
				}
			}
		}
		return out
	case sub == 0x80 || sub == 0x81:
		return [][]byte{error10(0xFF, sub, reg, err10InvalidAddress)}
	}
	return [][]byte{error10(0xFF, sub, reg, err10InvalidSubID)}
}

// link is the 0x41 report for a slot: protocol, device info with bit 6 set
// while offline, and the wireless product id, low byte first.
func (r *Receiver) link(slot byte, p *Paired) []byte {
	info := p.Kind & 0x0F
	if !p.Online {
		info |= 0x40
	}
	protocol := r.Protocol
	if protocol == 0 {
		protocol = 0x04
	}
	return short(slot, 0x41, protocol, []byte{info, byte(p.WPID), byte(p.WPID >> 8)})
}

func short(idx, b2, b3 byte, data []byte) []byte {
	r := make([]byte, 7)
	r[0] = hidraw.ReportShort
	r[1] = idx
	r[2] = b2
	r[3] = b3
	copy(r[4:], data)
	return r
}

func error10(idx, sub, reg, code byte) []byte {
	return short(idx, 0x8F, sub, []byte{reg, code})
}

// RegisterWrites returns the register writes the receiver took.
func (r *Receiver) RegisterWrites() [][4]byte {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([][4]byte(nil), r.Writes...)
}
