package hidpp

import "slices"

// Allowlist names the functions of each feature a device may be sent.
// Anything else is refused before it reaches the wire. Firmware update
// features never appear in one.
type Allowlist map[uint16][]byte

// Permits reports whether function fn of feature is on the list.
func (a Allowlist) Permits(feature uint16, fn byte) bool {
	return slices.Contains(a[feature], fn)
}

// With returns a new list holding a's entries and other's.
func (a Allowlist) With(other Allowlist) Allowlist {
	out := Allowlist{}
	for _, src := range []Allowlist{a, other} {
		for feature, fns := range src {
			for _, fn := range fns {
				if !out.Permits(feature, fn) {
					out[feature] = append(out[feature], fn)
				}
			}
		}
	}
	return out
}

// ReadOnly is every call that asks a device something without changing it.
// The probe and the backup run under it and nothing more.
var ReadOnly = Allowlist{
	FeatureRoot:            {0, 1}, // feature lookup, protocol version
	FeatureFeatureSet:      {0, 1}, // count, feature at index
	FeatureFirmware:        {0, 1}, // device info, firmware entity
	FeatureDeviceName:      {0, 1, 2},
	FeatureAdjustableDPI:   {0, 1, 2}, // sensor count, dpi list, current dpi
	FeatureReportRate:      {0, 1},    // rate list, current rate
	FeatureOnboardProfiles: {0, 2, 4, 5, 0x0B},
	FeatureColorLEDEffects: {0, 1, 2}, // info, zone info, zone effect info
	FeaturePerKeyLighting:  {0, 1, 2}, // info, key type info, read key colours
	// getInfo of the device, a cluster or an effect; nothing else of
	// 0x8071 only reads.
	FeatureRGBEffects: {0},
	FeatureBrightness: {0, 1}, // range, current
	// The key presence bitmap; 0x8081 has no colour readback.
	FeaturePerKeyLightingV2: {0},
}
