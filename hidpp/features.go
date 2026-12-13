package hidpp

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// Feature ids this program knows by name.
const (
	FeatureRoot              uint16 = 0x0000
	FeatureFeatureSet        uint16 = 0x0001
	FeatureFirmware          uint16 = 0x0003
	FeatureDeviceName        uint16 = 0x0005
	FeatureBattery           uint16 = 0x1000
	FeatureUnifiedBattery    uint16 = 0x1004
	FeatureLEDControl        uint16 = 0x1300
	FeatureReprogControls    uint16 = 0x1B04
	FeatureHITS              uint16 = 0x1B0C
	FeatureAdjustableDPI     uint16 = 0x2201
	FeatureExtendedDPI       uint16 = 0x2202
	FeatureDisableKeys       uint16 = 0x4521
	FeatureDisableKeysUsage  uint16 = 0x4522
	FeatureBrightness        uint16 = 0x8040
	FeatureReportRate        uint16 = 0x8060
	FeatureExtendedRate      uint16 = 0x8061
	FeatureColorLEDEffects   uint16 = 0x8070
	FeatureRGBEffects        uint16 = 0x8071
	FeaturePerKeyLighting    uint16 = 0x8080
	FeaturePerKeyLightingV2  uint16 = 0x8081
	FeatureOnboardProfiles   uint16 = 0x8100
	FeatureProfileManagement uint16 = 0x8101
	FeatureMouseButtonSpy    uint16 = 0x8110
)

// FeatureNames names the features a probe reports, for people reading it.
var FeatureNames = map[uint16]string{
	FeatureRoot:              "root",
	FeatureFeatureSet:        "feature set",
	0x0002:                   "feature info",
	FeatureFirmware:          "firmware",
	FeatureDeviceName:        "device name",
	0x00C2:                   "dfu control signed",
	0x00D0:                   "dfu",
	FeatureBattery:           "battery",
	FeatureUnifiedBattery:    "unified battery",
	FeatureLEDControl:        "led control",
	0x1802:                   "device reset",
	0x1806:                   "config device props",
	FeatureReprogControls:    "reprog controls v4",
	FeatureHITS:              "hits",
	FeatureAdjustableDPI:     "adjustable dpi",
	FeatureExtendedDPI:       "extended adjustable dpi",
	FeatureDisableKeys:       "disable keys",
	FeatureDisableKeysUsage:  "disable keys by usage",
	FeatureBrightness:        "brightness control",
	FeatureReportRate:        "report rate",
	FeatureExtendedRate:      "extended report rate",
	FeatureColorLEDEffects:   "color led effects",
	FeatureRGBEffects:        "rgb effects",
	FeaturePerKeyLighting:    "per-key lighting",
	FeaturePerKeyLightingV2:  "per-key lighting v2",
	FeatureOnboardProfiles:   "onboard profiles",
	FeatureProfileManagement: "profile management",
	FeatureMouseButtonSpy:    "mouse button spy",
}

// FeatureIndex returns the index of feature on this device, asking the root
// feature the first time. A feature the device lacks returns ErrNotSupported,
// and that answer is cached too.
func (d *Device) FeatureIndex(ctx context.Context, feature uint16) (byte, error) {
	d.mu.Lock()
	idx, known := d.features[feature]
	d.mu.Unlock()
	if known {
		if idx == 0 && feature != FeatureRoot {
			return 0, ErrNotSupported
		}
		return idx, nil
	}
	out, err := d.request(ctx, 0, 0, []byte{byte(feature >> 8), byte(feature)})
	if err != nil {
		return 0, err
	}
	if len(out) < 1 {
		return 0, fmt.Errorf("hid++: short reply to the feature lookup")
	}
	d.mu.Lock()
	d.features[feature] = out[0]
	d.mu.Unlock()
	if out[0] == 0 {
		return 0, ErrNotSupported
	}
	return out[0], nil
}

// Has reports whether the device has feature.
func (d *Device) Has(ctx context.Context, feature uint16) (bool, error) {
	_, err := d.FeatureIndex(ctx, feature)
	if errors.Is(err, ErrNotSupported) {
		return false, nil
	}
	return err == nil, err
}

// Protocol pings the device and returns its HID++ protocol version. A
// receiver, which speaks HID++ 1.0 at its own index, answers with a 1.0
// error, reported as version 1.0.
func (d *Device) Protocol(ctx context.Context) (major, minor byte, err error) {
	const ping = 0x5A
	out, err := d.request(ctx, 0, 1, []byte{0, 0, ping})
	if _, ok := errors.AsType[*Error10](err); ok {
		return 1, 0, nil
	}
	if err != nil {
		return 0, 0, err
	}
	if len(out) < 3 || out[2] != ping {
		return 0, 0, fmt.Errorf("hid++: the ping was not echoed")
	}
	return out[0], out[1], nil
}

// Feature is one entry of the device's feature table.
type Feature struct {
	Index    byte   `json:"index"`
	ID       uint16 `json:"id"`
	Name     string `json:"name,omitempty"`
	Hidden   bool   `json:"hidden,omitempty"`
	Internal bool   `json:"internal,omitempty"`
	Obsolete bool   `json:"obsolete,omitempty"`
	Version  byte   `json:"version"`
}

// Features lists the device's whole feature table through the feature set
// feature, and fills the index cache with it.
func (d *Device) Features(ctx context.Context) ([]Feature, error) {
	count, err := d.Call(ctx, FeatureFeatureSet, 0)
	if err != nil {
		return nil, err
	}
	if len(count) < 1 {
		return nil, fmt.Errorf("hid++: short reply to the feature count")
	}
	list := []Feature{{Index: 0, ID: FeatureRoot, Name: FeatureNames[FeatureRoot]}}
	for i := 1; i <= int(count[0]); i++ {
		out, err := d.Call(ctx, FeatureFeatureSet, 1, byte(i))
		if err != nil {
			return nil, fmt.Errorf("hid++: feature %d of %d: %w", i, count[0], err)
		}
		if len(out) < 4 {
			return nil, fmt.Errorf("hid++: short reply for feature %d", i)
		}
		f := Feature{
			Index:    byte(i),
			ID:       uint16(out[0])<<8 | uint16(out[1]),
			Obsolete: out[2]&0x80 != 0,
			Hidden:   out[2]&0x40 != 0,
			Internal: out[2]&0x20 != 0,
			Version:  out[3],
		}
		f.Name = FeatureNames[f.ID]
		list = append(list, f)
		d.mu.Lock()
		d.features[f.ID] = f.Index
		d.mu.Unlock()
	}
	return list, nil
}

// Name reads the device's name through the device name feature.
func (d *Device) Name(ctx context.Context) (string, error) {
	out, err := d.Call(ctx, FeatureDeviceName, 0)
	if err != nil {
		return "", err
	}
	if len(out) < 1 {
		return "", fmt.Errorf("hid++: short reply to the name length")
	}
	length := int(out[0])
	var b strings.Builder
	for b.Len() < length {
		chunk, err := d.Call(ctx, FeatureDeviceName, 1, byte(b.Len()))
		if err != nil {
			return "", err
		}
		n := min(length-b.Len(), len(chunk))
		if n == 0 {
			break
		}
		for _, c := range chunk[:n] {
			if c == 0 {
				return b.String(), nil
			}
			b.WriteByte(c)
		}
	}
	return b.String(), nil
}

// Kinds the device name feature reports.
var kindNames = map[byte]string{
	0: "keyboard", 1: "remote control", 2: "numpad", 3: "mouse", 4: "touchpad",
	5: "trackball", 6: "presenter", 7: "receiver", 8: "headset", 9: "webcam",
	10: "steering wheel", 11: "joystick", 12: "gamepad", 13: "dock",
	14: "speaker", 15: "microphone", 16: "illumination light",
	17: "programmable controller", 18: "car simulator pedals", 19: "adapter",
}

// Kind reads what sort of device this is: mouse, keyboard and so on.
func (d *Device) Kind(ctx context.Context) (string, error) {
	out, err := d.Call(ctx, FeatureDeviceName, 2)
	if err != nil {
		return "", err
	}
	if len(out) < 1 {
		return "", fmt.Errorf("hid++: short reply to the device kind")
	}
	if name, ok := kindNames[out[0]]; ok {
		return name, nil
	}
	return fmt.Sprintf("kind %d", out[0]), nil
}

// Info is what the firmware feature says about the device.
type Info struct {
	UnitID   string     `json:"unitId,omitempty"`
	ModelID  string     `json:"modelId,omitempty"`
	Firmware []Firmware `json:"firmware"`
}

// Firmware is one firmware entity: the application, the bootloader and so on.
type Firmware struct {
	Type    string `json:"type"`
	Version string `json:"version"`
	Active  bool   `json:"active,omitempty"`
}

var firmwareTypes = map[byte]string{0: "main", 1: "bootloader", 2: "hardware", 3: "touchpad", 4: "optical sensor"}

// Info reads the unit id, model id and firmware versions. The version reads
// the way Logitech prints it, such as "U1 27.03.B0010".
func (d *Device) Info(ctx context.Context) (Info, error) {
	out, err := d.Call(ctx, FeatureFirmware, 0)
	if err != nil {
		return Info{}, err
	}
	if len(out) < 13 {
		return Info{}, fmt.Errorf("hid++: short reply to the device info")
	}
	info := Info{
		UnitID:  fmt.Sprintf("%02X%02X%02X%02X", out[1], out[2], out[3], out[4]),
		ModelID: fmt.Sprintf("%02X%02X%02X%02X%02X%02X", out[7], out[8], out[9], out[10], out[11], out[12]),
	}
	for i := 0; i < int(out[0]); i++ {
		fw, err := d.Call(ctx, FeatureFirmware, 1, byte(i))
		if err != nil {
			return info, fmt.Errorf("hid++: firmware entity %d: %w", i, err)
		}
		if len(fw) < 9 {
			continue
		}
		kind, ok := firmwareTypes[fw[0]&0x0F]
		if !ok {
			kind = fmt.Sprintf("type %d", fw[0]&0x0F)
		}
		prefix := strings.TrimRight(strings.Map(func(r rune) rune {
			if r < 0x20 || r > 0x7E {
				return -1
			}
			return r
		}, string(fw[1:4])), " ")
		info.Firmware = append(info.Firmware, Firmware{
			Type:    kind,
			Version: fmt.Sprintf("%s %02X.%02X.B%02X%02X", prefix, fw[4], fw[5], fw[6], fw[7]),
			Active:  fw[8]&0x01 != 0,
		})
	}
	return info, nil
}
