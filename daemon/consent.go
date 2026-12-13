package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"time"

	"github.com/karamble/logimarchy/hidpp"
	"github.com/karamble/logimarchy/onboard"
	"github.com/karamble/logimarchy/probe"
	"github.com/karamble/logimarchy/proto"
)

// A mouse's memory is written without asking only when its model and
// memory layout are known to work: verified in verifiedLayouts, on the
// hardware this program was made on. Any other is untested, and the first
// write to it waits for the user to accept that, or for the self-test to
// pass on it. Either is remembered in consent.json, per model and layout,
// so the question comes once.

const consentFile = "consent.json"

// Tiers a device's memory is in.
const (
	TierVerified = "verified"
	TierAccepted = "accepted"
	TierUntested = "untested"
)

// Consent is one model and layout the user accepted, or whose self-test
// passed here.
type Consent struct {
	At       string `json:"at"`
	SelfTest bool   `json:"selfTest,omitempty"`
}

func consentKey(id, layout string) string { return id + " " + layout }

func (d *Daemon) loadConsent() {
	d.mu.Lock()
	d.consent = map[string]Consent{}
	d.mu.Unlock()
	if d.opts.Store == nil {
		return
	}
	b, err := d.opts.Store.Read(consentFile, 0o600)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			d.log.Warn("reading the accepted devices failed", "err", err)
		}
		return
	}
	var c map[string]Consent
	if err := json.Unmarshal(b, &c); err != nil {
		d.log.Warn("the accepted devices do not parse", "err", err)
		return
	}
	d.mu.Lock()
	d.consent = c
	d.mu.Unlock()
}

// recordConsent remembers a model and layout, once.
func (d *Daemon) recordConsent(id, layout string, selfTest bool) {
	d.mu.Lock()
	key := consentKey(id, layout)
	prev, had := d.consent[key]
	if had && (prev.SelfTest || !selfTest) {
		d.mu.Unlock()
		return
	}
	d.consent[key] = Consent{At: time.Now().UTC().Format(time.RFC3339), SelfTest: selfTest}
	c := make(map[string]Consent, len(d.consent))
	for k, v := range d.consent {
		c[k] = v
	}
	d.mu.Unlock()
	if d.opts.Store == nil {
		return
	}
	b, _ := json.MarshalIndent(c, "", "  ")
	if err := d.opts.Store.Write(consentFile, append(b, '\n'), 0o600); err != nil {
		d.log.Warn("remembering an accepted device failed", "err", err)
	}
}

// tier says how far a device's memory layout is trusted.
func (d *Daemon) tier(p probe.Device) string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.tierLocked(p)
}

// tierLocked is tier with the daemon's lock held.
func (d *Daemon) tierLocked(p probe.Device) string {
	if p.Onboard == nil {
		return ""
	}
	if verifiedLayouts[p.Node.USBID] == p.Onboard.Layout {
		return TierVerified
	}
	if _, ok := d.consent[consentKey(p.Node.USBID, p.Onboard.Layout)]; ok {
		return TierAccepted
	}
	return TierUntested
}

// gate decides whether a mouse's memory may be written: a layout verified
// or accepted, or accepted with this write, which is remembered; and the
// read-only check passing, so nothing is written over memory that does not
// read as expected.
func (d *Daemon) gate(ctx context.Context, dev *hidpp.Device, p probe.Device, accept bool) error {
	if p.Onboard == nil {
		return &proto.Error{Kind: proto.KindUnsupported, Message: "this device has no onboard profiles"}
	}
	if d.tier(p) == TierUntested {
		if !accept {
			return &proto.Error{Kind: "not_accepted", Message: fmt.Sprintf(
				"writing %s, whose memory is laid out as %s, has not been verified on hardware yet; run the self-test, or accept the risk",
				p.Node.USBID, p.Onboard.Layout)}
		}
		d.recordConsent(p.Node.USBID, p.Onboard.Layout, false)
	}
	r, err := onboard.Check(ctx, dev)
	if err != nil {
		return err
	}
	if !r.Passed {
		var failed []string
		for _, it := range r.Items {
			if !it.OK {
				failed = append(failed, strings.TrimSpace(it.Name+" "+it.Detail))
			}
		}
		return &proto.Error{Kind: "check_failed", Message: "the memory does not read as expected, so nothing was written: " + strings.Join(failed, "; ")}
	}
	return nil
}
