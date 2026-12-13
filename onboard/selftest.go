package onboard

import (
	"bytes"
	"context"
	"fmt"
	"time"

	"github.com/karamble/logimarchy/hidpp"
)

// Reload strategies: how to make the firmware load a profile that was
// rewritten while it is active. The firmware reads a profile from memory
// when it switches to it, so a write to the active one does nothing until
// something makes it switch.
const (
	ReloadReselect = "reselect" // select the active profile again
	ReloadMode     = "mode"     // host mode, then onboard again
	ReloadBounce   = "bounce"   // switch to another enabled profile and back
)

// SelfTestStep is one stage of the self-test.
type SelfTestStep struct {
	Name   string `json:"name"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail,omitempty"`
}

// SelfTestReport is the self-test's outcome. Restored is the one that
// matters most: every sector it touched holds what it held before.
type SelfTestReport struct {
	Passed   bool           `json:"passed"`
	Spare    int            `json:"spareProfile"`
	Reload   []string       `json:"reloadThatWorked"`
	Restored bool           `json:"restored"`
	Steps    []SelfTestStep `json:"steps"`
}

func (r *SelfTestReport) step(name string, ok bool, detail string, args ...any) bool {
	r.Steps = append(r.Steps, SelfTestStep{Name: name, OK: ok, Detail: fmt.Sprintf(detail, args...)})
	return ok
}

// SelfTest exercises the write path on a spare profile and puts everything
// back. It needs the device in onboard mode with at least two enabled
// profiles, so it can switch away from the spare and back. dev must allow
// Control and Write.
func SelfTest(ctx context.Context, dev *hidpp.Device, lim Limits) (r SelfTestReport, err error) {
	desc, err := ReadDescription(ctx, dev)
	if err != nil {
		return r, err
	}
	if !desc.Decodable() {
		return r, fmt.Errorf("onboard: layout %s is not one this program reads", desc.Layout())
	}
	mode, err := ReadMode(ctx, dev)
	if err != nil {
		return r, err
	}
	if mode != ModeOnboard {
		return r, fmt.Errorf("onboard: the self-test needs the mouse in onboard mode")
	}
	dir, err := ReadSector(ctx, dev, 0, desc.SectorSize)
	if err != nil {
		return r, err
	}
	entries, err := ParseDirectory(dir)
	if err != nil {
		return r, err
	}
	active, err := ReadCurrentProfile(ctx, dev)
	if err != nil {
		return r, err
	}
	slot, err := ReadDPIIndex(ctx, dev)
	if err != nil {
		return r, err
	}
	var enabled []int
	for _, e := range entries {
		if e.Enabled && e.Sector > 0 && e.Sector < ROMBase {
			enabled = append(enabled, int(e.Sector))
		}
	}
	if len(enabled) < 2 {
		return r, fmt.Errorf("onboard: the self-test needs two enabled profiles to switch between")
	}
	// The spare is the last enabled profile that is not the active one.
	for _, s := range enabled {
		if s != active {
			r.Spare = s
		}
	}
	spare := uint16(r.Spare)

	// Everything the test may touch, as it is now.
	original := map[uint16][]byte{0: dir}
	for _, s := range enabled {
		b, err := ReadSector(ctx, dev, uint16(s), desc.SectorSize)
		if err != nil {
			return r, err
		}
		original[uint16(s)] = b
	}

	liveDPI := func() (int, error) {
		cur, err := dev.Call(ctx, hidpp.FeatureAdjustableDPI, 2, 0)
		if err != nil {
			return 0, err
		}
		if len(cur) < 3 {
			return 0, fmt.Errorf("short reply to the live DPI")
		}
		return int(cur[1])<<8 | int(cur[2]), nil
	}
	// Values no profile is likely to hold, inside the device's range.
	testA, testB := lim.pick(1150), lim.pick(1350)

	restore := func() {
		// Back to the original profile and slot first, then every sector.
		_ = SelectProfile(ctx, dev, active)
		for _, s := range append([]int{r.Spare}, enabled...) {
			sec := uint16(s)
			if cur, err := ReadSector(ctx, dev, sec, desc.SectorSize); err == nil && !bytes.Equal(cur, original[sec]) {
				_, _ = WriteVerified(ctx, dev, sec, cur, original[sec])
			}
		}
		_ = SelectProfile(ctx, dev, active)
		_ = SelectDPIIndex(ctx, dev, slot)
		ok := true
		for sec, want := range original {
			got, err := ReadSector(ctx, dev, sec, desc.SectorSize)
			ok = ok && err == nil && bytes.Equal(got, want)
		}
		r.Restored = ok
		r.step("every sector back as it was", ok, "")
	}
	// The verdict is set on the way out, after the restore, which is why the
	// results are named: a deferred change to an unnamed result is lost.
	defer func() {
		r.Passed = r.Restored
		for _, s := range r.Steps {
			r.Passed = r.Passed && (s.OK || s.Name == "reload by "+ReloadReselect || s.Name == "reload by "+ReloadMode || s.Name == "reload by "+ReloadBounce)
		}
		r.Passed = r.Passed && len(r.Reload) > 0
	}()

	// 1. Write the spare with a single test step and read it back.
	editA, err := Edit{DPI: []int{testA}}.Apply(original[spare], lim)
	if err != nil {
		return r, err
	}
	if _, err := WriteVerified(ctx, dev, spare, original[spare], editA); !r.step("write the spare profile and read it back", err == nil, "%v", errText(err)) {
		restore()
		return r, nil
	}
	// 2. Switching to it loads what was written.
	if err := SelectProfile(ctx, dev, r.Spare); !r.step("switch to the spare profile", err == nil, "%v", errText(err)) {
		restore()
		return r, nil
	}
	time.Sleep(150 * time.Millisecond)
	got, err := liveDPI()
	r.step("the sensor runs at the written DPI", err == nil && got == testA, "wanted %d, the sensor runs at %d", testA, got)

	// 3. Rewrite it while active, and find what makes the firmware load it.
	prev := editA
	for i, strategy := range []string{ReloadReselect, ReloadMode, ReloadBounce} {
		want := testB
		if i%2 == 1 {
			want = testA
		}
		next, err := Edit{DPI: []int{want}}.Apply(prev, lim)
		if err != nil {
			return r, err
		}
		if _, err := WriteVerified(ctx, dev, spare, prev, next); err != nil {
			r.step("rewrite the active spare", false, "%v", err)
			break
		}
		prev = next
		switch strategy {
		case ReloadReselect:
			err = SelectProfile(ctx, dev, r.Spare)
		case ReloadMode:
			if err = SetMode(ctx, dev, ModeHost); err == nil {
				err = SetMode(ctx, dev, ModeOnboard)
			}
		case ReloadBounce:
			if err = SelectProfile(ctx, dev, active); err == nil {
				err = SelectProfile(ctx, dev, r.Spare)
			}
		}
		time.Sleep(150 * time.Millisecond)
		got, gerr := liveDPI()
		worked := err == nil && gerr == nil && got == want
		r.step("reload by "+strategy, worked, "wanted %d, the sensor runs at %d", want, got)
		if worked {
			r.Reload = append(r.Reload, strategy)
		}
	}
	restore()
	return r, nil
}

// pick returns v, or the nearest value the device accepts.
func (lim Limits) pick(v int) int {
	if lim.DPIStep > 0 {
		v = lim.MinDPI + (v-lim.MinDPI)/lim.DPIStep*lim.DPIStep
	}
	if lim.MaxDPI > 0 {
		v = max(lim.MinDPI, min(lim.MaxDPI, v))
	}
	return v
}
