package onboard

import (
	"context"

	"github.com/karamble/logimarchy/hidpp"
)

// SpyFeature is the mouse button spy: while it runs, the mouse reports
// which physical buttons are down, whatever they are bound to, and every
// button keeps doing its job. Facts from cvuchener/hidpp's IMouseButtonSpy
// (read, not copied).
const SpyFeature = hidpp.FeatureMouseButtonSpy

// Spy lists the calls identify needs: count, start and stop. The spy's
// remapping functions are left off: they act in host mode only.
var Spy = hidpp.Allowlist{SpyFeature: {0, 1, 2}}

// StartSpy starts the button reports.
func StartSpy(ctx context.Context, dev *hidpp.Device) error {
	_, err := dev.Call(ctx, SpyFeature, 1)
	return err
}

// StopSpy stops them.
func StopSpy(ctx context.Context, dev *hidpp.Device) error {
	_, err := dev.Call(ctx, SpyFeature, 2)
	return err
}

// PressedButtons decodes a spy report: sixteen button states, one bit per
// button, big-endian, bit 0 being button 1, as the G502 HERO confirmed. It
// returns the buttons that are down, counted from 1.
func PressedButtons(params []byte) []int {
	if len(params) < 2 {
		return []int{}
	}
	bits := uint16(params[0])<<8 | uint16(params[1])
	// Empty rather than nil, so a release reaches the panel as [], not null.
	down := []int{}
	for i := range 16 {
		if bits&(1<<i) != 0 {
			down = append(down, i+1)
		}
	}
	return down
}
